package mirrorcfg

import (
	"testing"
)

func TestDropCollidingDestinations(t *testing.T) {
	t.Parallel()

	mapping := &MirrorMapping{
		Projects: map[string]*MirroringOptions{
			"src/g/app": {DestinationPath: "m/G/app"}, // discovered in src/g
			"src/g/lib": {DestinationPath: "m/g/lib"}, // discovered in src/g
			"other/app": {DestinationPath: "m/g/app"}, // configured
		},
		Groups: map[string]*MirroringOptions{"src/g": {DestinationPath: "m/g"}},
	}

	errs := mapping.DropCollidingDestinations(map[string]struct{}{"other/app": {}}, map[string]struct{}{"src/g": {}})
	if len(errs) != 1 {
		t.Fatalf("errors = %v, want one", errs)
	}

	if _, kept := mapping.GetProject("src/g/app"); kept {
		t.Error("the discovered project took the destination of a configured one")
	}

	for _, source := range []string{"other/app", "src/g/lib"} {
		if _, kept := mapping.GetProject(source); !kept {
			t.Errorf("%s was dropped", source)
		}
	}
}

func TestCheckRefusesAProjectAndAGroupWithOneDestination(t *testing.T) {
	t.Parallel()

	mapping := &MirrorMapping{
		Projects: map[string]*MirroringOptions{"src/app": {DestinationPath: "m/app"}},
		Groups:   map[string]*MirroringOptions{"other/app": {DestinationPath: "m/App"}},
	}

	if problems := mapping.check(); problems == 0 {
		t.Error("a project and a group share a destination path")
	}
}
