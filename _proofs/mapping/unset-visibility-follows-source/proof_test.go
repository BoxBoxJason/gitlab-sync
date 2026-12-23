//proof:target internal/mirrorcfg

package mirrorcfg

import (
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestProofUnsetVisibilityFollowsSource runs VisibilityFor on every option and source visibility.
func TestProofUnsetVisibilityFollowsSource(t *testing.T) {
	t.Parallel()

	visibilities := []gitlab.VisibilityValue{gitlab.PrivateVisibility, gitlab.InternalVisibility, gitlab.PublicVisibility}

	for _, source := range append(visibilities, "") {
		want := source
		if source == "" {
			want = gitlab.PrivateVisibility
		}

		for _, options := range []*MirroringOptions{nil, {}} {
			if got := options.VisibilityFor(source); got != want {
				t.Errorf("without the option, a source of visibility %q gives %q, want %q", source, got, want)
			}
		}

		for _, asked := range visibilities {
			if got := (&MirroringOptions{Visibility: new(string(asked))}).VisibilityFor(source); got != asked {
				t.Errorf("with the option %q, a source of visibility %q gives %q", asked, source, got)
			}
		}
	}
}
