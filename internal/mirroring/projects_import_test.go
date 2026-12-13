package mirroring

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// fakeImports serves the project creation, import status and deletion
// endpoints of a destination, and records what it received.
type fakeImports struct {
	// statuses are the import statuses served one after the other, the last
	// one forever.
	statuses []string
	requests []string
	created  []map[string]any
	mu       sync.Mutex
	// refuseImports answers a creation with an import URL with a 422.
	refuseImports bool
	// refuseDeletions answers a deletion with a 403.
	refuseDeletions bool
}

func (f *fakeImports) record(request string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.requests = append(f.requests, request)
}

func (f *fakeImports) nextStatus() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	status := f.statuses[0]
	if len(f.statuses) > 1 {
		f.statuses = f.statuses[1:]
	}

	return status
}

func (f *fakeImports) install(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v4/projects", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		var created map[string]any

		err = json.Unmarshal(body, &created)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		f.mu.Lock()
		f.created = append(f.created, created)
		f.mu.Unlock()

		_, importing := created["import_url"]
		f.record(fmt.Sprintf("POST /projects import=%v", importing))

		if importing && f.refuseImports {
			writeJSONResponse(w, http.StatusUnprocessableEntity, `{"message": "http://REDACTED@source/app.git is not a valid HTTP Git repository"}`)

			return
		}

		status := "none"
		if importing {
			status = importScheduled
		}

		writeJSONResponse(w, http.StatusCreated, fmt.Sprintf(`{"id": %d, "path_with_namespace": "copy/app", "import_status": %q}`, len(f.created), status))
	})
	mux.HandleFunc("GET /api/v4/projects/{id}/import", func(w http.ResponseWriter, r *http.Request) {
		status := f.nextStatus()
		f.record(r.Method + " /import " + status)
		writeJSONResponse(w, http.StatusOK, fmt.Sprintf(`{"import_status": %q, "import_error": "fetch failed"}`, status))
	})
	mux.HandleFunc("DELETE /api/v4/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.record("DELETE " + r.URL.RawQuery)

		if f.refuseDeletions {
			writeJSONResponse(w, http.StatusForbidden, `{"message": "403 Forbidden"}`)

			return
		}

		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("GET /api/v4/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.record(r.Method + " /projects")
		writeJSONResponse(w, http.StatusOK, `{"id": 1, "path_with_namespace": "copy/app-deletion_scheduled-1"}`)
	})
}

func newImportTest(t *testing.T, fake *fakeImports) *GitlabInstance {
	t.Helper()

	mux, instance := setupEmptyTestServer(t, RoleDestination)
	fake.install(mux)

	instance.repositoryImport = &repositoryImport{
		sourceAuth:   helpers.BuildHTTPAuth("", "source-secret"),
		timeout:      time.Second,
		pollInterval: time.Millisecond,
	}

	return instance
}

var importedSource = &gitlab.Project{PathWithNamespace: "team/app", HTTPURLToRepo: "https://source.example/team/app.git", DefaultBranch: "main"}

func TestCreateDestinationProjectImports(t *testing.T) {
	t.Parallel()

	fake := &fakeImports{statuses: []string{importScheduled, importStarted, importFinished}}
	instance := newImportTest(t, fake)

	project, err := instance.createDestinationProject(&gitlab.CreateProjectOptions{Name: new("app")}, importedSource)
	if err != nil {
		t.Fatalf("createDestinationProject: %v", err)
	}

	if project.ImportStatus != importFinished || importInProgress(project) {
		t.Errorf("import status = %q, want %q", project.ImportStatus, importFinished)
	}

	want := "POST /projects import=true,GET /import scheduled,GET /import started,GET /import finished"
	if got := strings.Join(fake.requests, ","); got != want {
		t.Errorf("requests = %s, want %s", got, want)
	}

	url, isString := fake.created[0]["import_url"].(string)
	if !isString || url != "https://"+helpers.DefaultGitUser+":source-secret@source.example/team/app.git" {
		t.Errorf("import_url = %q, want the source URL with its credentials", url)
	}
}

func TestCreateDestinationProjectFallsBackWhenTheImportIsRefused(t *testing.T) {
	t.Parallel()

	fake := &fakeImports{statuses: []string{importFinished}, refuseImports: true}
	instance := newImportTest(t, fake)

	project, err := instance.createDestinationProject(&gitlab.CreateProjectOptions{Name: new("app")}, importedSource)
	if err != nil {
		t.Fatalf("createDestinationProject: %v", err)
	}

	if importInProgress(project) {
		t.Error("the fallback project is taken for one still importing")
	}

	want := "POST /projects import=true,POST /projects import=false"
	if got := strings.Join(fake.requests, ","); got != want {
		t.Errorf("requests = %s, want %s", got, want)
	}
}

func TestCreateDestinationProjectReplacesAFailedImport(t *testing.T) {
	t.Parallel()

	fake := &fakeImports{statuses: []string{importStarted, "failed"}}
	instance := newImportTest(t, fake)

	if _, err := instance.createDestinationProject(&gitlab.CreateProjectOptions{Name: new("app")}, importedSource); err != nil {
		t.Fatalf("createDestinationProject: %v", err)
	}

	want := "POST /projects import=true,GET /import started,GET /import failed," +
		"DELETE ,GET /projects,DELETE full_path=copy%2Fapp-deletion_scheduled-1&permanently_remove=true," +
		"POST /projects import=false"
	if got := strings.Join(fake.requests, ","); got != want {
		t.Errorf("requests = %s, want %s", got, want)
	}
}

func TestCreateDestinationProjectKeepsAFailedImportItCannotDelete(t *testing.T) {
	t.Parallel()

	fake := &fakeImports{statuses: []string{"failed"}, refuseDeletions: true}
	instance := newImportTest(t, fake)

	project, err := instance.createDestinationProject(&gitlab.CreateProjectOptions{Name: new("app")}, importedSource)
	if err != nil {
		t.Fatalf("createDestinationProject: %v", err)
	}

	if project.ImportStatus != "failed" || instance.importingRepository(project) {
		t.Errorf("import status = %q, want the failed import kept for the mirroring", project.ImportStatus)
	}

	want := "POST /projects import=true,GET /import failed,DELETE "
	if got := strings.Join(fake.requests, ","); got != want {
		t.Errorf("requests = %s, want %s", got, want)
	}
}

func TestCreateDestinationProjectLeavesALongImportRunning(t *testing.T) {
	t.Parallel()

	fake := &fakeImports{statuses: []string{importStarted}}
	instance := newImportTest(t, fake)
	instance.repositoryImport.timeout = 20 * time.Millisecond

	project, err := instance.createDestinationProject(&gitlab.CreateProjectOptions{Name: new("app")}, importedSource)
	if err != nil {
		t.Fatalf("createDestinationProject: %v", err)
	}

	if !importInProgress(project) {
		t.Errorf("import status = %q, want an import still in progress", project.ImportStatus)
	}

	for _, request := range fake.requests {
		if strings.HasPrefix(request, "DELETE") {
			t.Errorf("a running import was deleted: %v", fake.requests)
		}
	}
}

func TestCreateDestinationProjectDoesNotImportEmptyRepositories(t *testing.T) {
	t.Parallel()

	fake := &fakeImports{statuses: []string{importFinished}}
	instance := newImportTest(t, fake)

	empty := *importedSource
	empty.DefaultBranch = ""

	if _, err := instance.createDestinationProject(&gitlab.CreateProjectOptions{Name: new("app")}, &empty); err != nil {
		t.Fatalf("createDestinationProject: %v", err)
	}

	if got := strings.Join(fake.requests, ","); got != "POST /projects import=false" {
		t.Errorf("requests = %s, want a single creation without import", got)
	}
}

func TestMirrorProjectGitSkipsRunningImports(t *testing.T) {
	t.Parallel()

	_, instance := setupEmptyTestServer(t, RoleDestination)

	// Any request would fail: the repository must be left alone.
	err := instance.MirrorProjectGit(instance, importedSource, &gitlab.Project{ID: 1, PathWithNamespace: "copy/app", ImportStatus: importStarted}, nil)
	if err != nil {
		t.Errorf("MirrorProjectGit: %v", err)
	}
}

func TestImportingRepositoryIgnoresPullMirrors(t *testing.T) {
	t.Parallel()

	instance := &GitlabInstance{}

	if !instance.importingRepository(&gitlab.Project{ImportStatus: importStarted}) {
		t.Error("a project still importing is not taken for one")
	}

	// The import status of a pull mirror tracks its updates.
	if instance.importingRepository(&gitlab.Project{ImportStatus: importStarted, Mirror: true}) {
		t.Error("a pull mirror being updated is taken for a project still importing")
	}
}
