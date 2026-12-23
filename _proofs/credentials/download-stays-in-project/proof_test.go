//proof:target internal/mirroring

package mirroring

import (
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// resolvedPath returns what a server that unescapes a path, then resolves its dot elements, reads.
func resolvedPath(t *testing.T, relativePath string) string {
	t.Helper()

	unescaped, err := url.PathUnescape(relativePath)
	if err != nil {
		t.Fatalf("%q was accepted, and cannot be unescaped: %v", relativePath, err)
	}

	var stack []string

	for element := range strings.SplitSeq(unescaped, "/") {
		switch element {
		case ".":
		case "..":
			stack = stack[:max(len(stack)-1, 0)]
		default:
			stack = append(stack, element)
		}
	}

	return strings.ToLower(strings.Join(stack, "/"))
}

// TestProofDownloadStaysInProject runs pathInProject on random variations of the paths of project files. The server
// resolves every accepted one below the project. The redirects of a download only keep the token on accepted paths.
func TestProofDownloadStaysInProject(t *testing.T) {
	t.Parallel()

	project := &gitlab.Project{ID: 1, PathWithNamespace: "Test/group"}
	roots := []string{"api/v4/projects/1/", "api/v4/projects/test/group/", "-/project/1/", "test/group/"}
	bases := []string{
		"api/v4/projects/1/packages/generic/a/1/f", "api/v4/projects/test%2Fgroup/uploads/s/f", "api/v4/projects/1/jobs/2/artifacts/f",
		"-/project/1/uploads/s/f", "test/group/uploads/s/f", "test/group/-/jobs/2/artifacts/raw/f",
	}
	pieces := []string{"..", ".", "%2e%2e", "%2E.", "%2F", "..%2f..", "a%2F..", "%252e%252e", "", "1", "2", "projects", "other", "test", "GROUP", "-", "%zz"}
	random := rand.New(rand.NewPCG(43, 44))
	accepted, refused := 0, 0

	variation := func() string {
		segments := strings.Split(bases[random.IntN(len(bases))], "/")

		for range random.IntN(4) {
			index, piece := random.IntN(len(segments)), pieces[random.IntN(len(pieces))]

			switch random.IntN(3) {
			case 0:
				segments[index] = piece
			case 1:
				segments[index] += piece
			default:
				segments = append(segments[:index], append([]string{piece}, segments[index:]...)...)
			}
		}

		return strings.Join(segments, "/")
	}

	for range 300_000 {
		path := variation()
		if !pathInProject(path, project) {
			refused++

			continue
		}

		accepted++

		below := false
		for _, root := range roots {
			below = below || strings.HasPrefix(resolvedPath(t, path), root)
		}

		if !below {
			t.Fatalf("%q was accepted, and leads to %q", path, resolvedPath(t, path))
		}
	}

	if accepted == 0 || refused == 0 {
		t.Fatalf("%d paths accepted, %d refused: both cases must occur", accepted, refused)
	}

	root := mustParseURL(t, "https://gitlab.example.com/")
	ctx := withDownloadScope(t.Context(), root, project)

	for range 5000 {
		first, second := variation(), variation()
		if _, err := url.Parse(root.String() + first); err != nil {
			continue
		}

		if _, err := url.Parse(root.String() + second); err != nil {
			continue
		}

		sent := followRedirects(ctx, t, []string{root.String() + first, root.String() + second})
		// The client resolves the dot elements of a redirect itself.
		requested := strings.TrimPrefix(sent[1].URL.EscapedPath(), "/")
		if holdsToken(sent[1]) != pathInProject(requested, project) {
			t.Fatalf("redirected to %q, token sent: %t", requested, holdsToken(sent[1]))
		}
	}
}
