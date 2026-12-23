//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
)

// pagedListing serves pages of items as every listing of GitLab, without a total.
type pagedListing struct {
	// pages holds the number of items of each page.
	pages []int
	// failing is the number of the page that is refused, 0 for none.
	failing int
}

func (l *pagedListing) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 || page > len(l.pages) {
		writeJSONResponse(w, http.StatusBadRequest, `{"message": "unexpected page"}`)

		return
	}

	if page == l.failing {
		writeJSONResponse(w, http.StatusForbidden, `{"message": "403 Forbidden"}`)

		return
	}

	var items []string
	for _, name := range l.names(page)[len(l.names(page-1)):] {
		// One object is a project, a group, a release and a branch rule.
		items = append(items, fmt.Sprintf(`{"path_with_namespace": %q, "full_path": %q, "tag_name": %q, "name": %q}`, name, name, name, name))
	}

	if page < len(l.pages) {
		w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
	}

	writeJSONResponse(w, http.StatusOK, "["+strings.Join(items, ",")+"]")
}

// names returns the names of the items of the first pages, in order.
func (l *pagedListing) names(pages int) []string {
	names := []string{}

	for page, size := range l.pages[:pages] {
		for item := range size {
			names = append(names, fmt.Sprintf("g/%03d-%d", page, item))
		}
	}

	return names
}

func namesOf[T any](items []T, err error, name func(T) string) ([]string, error) {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, name(item))
	}

	return names, err
}

// TestProofEveryPageIsRead reads listings of random sizes, empty pages included, with every function that follows
// pages. Each returns or stores all the items.
func TestProofEveryPageIsRead(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(33, 34))
	mapping := &mirrorcfg.MirrorMapping{Projects: map[string]*mirrorcfg.MirroringOptions{}, Groups: map[string]*mirrorcfg.MirroringOptions{}}
	group := &gitlab.Group{ID: 1, FullPath: "g"}

	readers := map[string]func(*GitlabInstance) ([]string, error){
		"/api/v4/projects": func(g *GitlabInstance) ([]string, error) {
			projects, err := g.FetchAllProjectsSmallInstance()

			return namesOf(projects, err, func(p *gitlab.Project) string { return p.PathWithNamespace })
		},
		"/api/v4/groups": func(g *GitlabInstance) ([]string, error) {
			groups, err := g.FetchAllGroupsSmallInstance()

			return namesOf(groups, err, func(p *gitlab.Group) string { return p.FullPath })
		},
		"/api/v4/projects/1/releases": func(g *GitlabInstance) ([]string, error) {
			releases, err := g.FetchProjectReleases(testProject)

			return namesOf(releases, err, func(r *gitlab.Release) string { return r.TagName })
		},
		"/api/v4/projects/1/protected_branches": func(g *GitlabInstance) ([]string, error) {
			rules, err := g.fetchProtectedBranches(testProject)

			return namesOf(rules, err, func(r *gitlab.ProtectedBranch) string { return r.Name })
		},
		"/api/v4/groups/1/projects": func(g *GitlabInstance) ([]string, error) {
			var done sync.WaitGroup

			done.Add(1)
			g.FetchAndProcessGroupProjects(group, "g", mapping, &done)
			done.Wait()

			return slices.Sorted(maps.Keys(g.Projects)), nil
		},
		"/api/v4/groups/1/subgroups": func(g *GitlabInstance) ([]string, error) {
			var done sync.WaitGroup

			done.Add(1)
			g.FetchAndProcessGroupSubgroups(group, "g", mapping, &done)
			done.Wait()

			return slices.Sorted(maps.Keys(g.Groups)), nil
		},
	}

	for path, read := range readers {
		for range 40 {
			listing := &pagedListing{pages: make([]int, 1+random.IntN(12))}
			for page := range listing.pages {
				listing.pages[page] = random.IntN(4)
			}

			mux, instance := setupEmptyTestServer(t, RoleDestination)
			mux.Handle("GET "+path, listing)

			got, err := read(instance)
			if want := listing.names(len(listing.pages)); err != nil || !slices.Equal(got, want) {
				t.Fatalf("%s: pages of %v items gave %v (%v), want %v", path, listing.pages, got, err, want)
			}
		}
	}
}
