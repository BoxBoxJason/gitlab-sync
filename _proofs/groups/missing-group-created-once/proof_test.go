//proof:target internal/mirroring

package mirroring

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofMissingGroupCreatedOnce has concurrent callers ensure the parents of sibling projects, on a server that
// fails some creations. Each parent is created at most once, and the callers that succeed get its ID.
func TestProofMissingGroupCreatedOnce(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(51, 52))
	mux, instance := setupEmptyTestServer(t, RoleDestination)
	api := newFakeGroupsAPI(t, mux)

	var (
		mu        sync.Mutex
		failures  = rand.New(rand.NewPCG(53, 54))
		created   = map[string]int{}
		succeeded int
	)

	mux.HandleFunc("POST /api/v4/groups", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fails := failures.IntN(4) == 0
		mu.Unlock()

		if fails {
			writeJSONResponse(w, http.StatusForbidden, `{"message": "403 Forbidden"}`)

			return
		}

		// The fake answers 400 when the path is taken, as GitLab does.
		status := &statusRecorder{ResponseWriter: w}
		api.handleCreate(status, r)

		mu.Lock()
		defer mu.Unlock()

		created[http.StatusText(status.status)]++
	})

	for run := range 200 {
		parent := fmt.Sprintf("top%d/mid", run)
		ids := make(chan int64, 8)

		var callers sync.WaitGroup

		for caller := range 1 + random.IntN(8) {
			callers.Go(func() {
				id, err := instance.EnsureParentNamespaceID(fmt.Sprintf("%s/project%d", parent, caller), gitlab.PrivateVisibility)
				if err == nil {
					ids <- id
				}
			})
		}

		callers.Wait()
		close(ids)

		for id := range ids {
			succeeded++

			if group := api.byPath[parent]; group == nil || group.ID != id {
				t.Fatalf("run %d: a caller got the ID %d for %+v", run, id, group)
			}
		}
	}

	if created["Bad Request"] > 0 || created["Created"] == 0 || succeeded == 0 {
		t.Fatalf("creations by status: %v, %d callers served", created, succeeded)
	}
}

// statusRecorder keeps the status of an answer.
type statusRecorder struct {
	http.ResponseWriter

	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}
