package mirrorcfg

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// TestOpenMirrorMapping tests opening and parsing a JSON file into a MirrorMapping.
func TestOpenMirrorMapping(t *testing.T) {
	t.Parallel()

	file := createTempTestFile(t, fakeValidMappingRaw)

	mapping, err := OpenMirrorMapping(file.Name())
	if err != nil {
		t.Fatalf("OpenMirrorMapping() error = %v", err)
	}

	// Check if projects and groups are equal
	if len(mapping.Projects) != len(fakeValidMapping.Projects) || len(mapping.Groups) != len(fakeValidMapping.Groups) {
		t.Fatalf("expected mapping to have %d projects and %d groups, got %d projects and %d groups", len(fakeValidMapping.Projects), len(fakeValidMapping.Groups), len(mapping.Projects), len(mapping.Groups))
	}
	for k, v := range mapping.Projects {
		if expected, ok := fakeValidMapping.Projects[k]; ok {
			if !reflect.DeepEqual(v, expected) {
				t.Errorf("expected project %s options %v, got %v", k, expected, v)
			}
		} else {
			t.Errorf("unexpected project %s in mapping", k)
		}
	}
	for k, v := range mapping.Groups {
		if expected, ok := fakeValidMapping.Groups[k]; ok {
			if !reflect.DeepEqual(v, expected) {
				t.Errorf("expected group %s options %v, got %v", k, expected, v)
			}
		} else {
			t.Errorf("unexpected group %s in mapping", k)
		}
	}
}

// TestOpenMirrorMappingNullOptions ensures a null mapping entry is reported as invalid instead of panicking.
func TestOpenMirrorMappingNullOptions(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{`{"projects": {"a/b": null}}`, `{"groups": {"a": null}}`} {
		file := createTempTestFile(t, raw)

		if _, err := OpenMirrorMapping(file.Name()); err == nil {
			t.Errorf("OpenMirrorMapping(%s) expected an error, got nil", raw)
		}
	}
}

func createTempTestFile(t *testing.T, fileContent string) *os.File {
	t.Helper()

	file, err := os.CreateTemp(t.TempDir(), "testfile")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}

	if _, err = file.WriteString(fileContent); err != nil {
		t.Fatalf("failed to write to temp file: %v", err)
	}

	err = file.Close()
	if err != nil {
		t.Fatalf("failed to close temp file: %v", err)
	}
	return file
}

// TestCheck tests the check method of MirrorMapping.
func TestCheck(t *testing.T) { //nolint:paralleltest // replaces the process-wide zap logger
	tests := []struct {
		name     string
		mapping  *MirrorMapping
		wantMsgs []string
	}{
		{
			name: "ValidMapping",
			mapping: &MirrorMapping{
				Projects: map[string]*MirroringOptions{
					fakeValidProject: {
						DestinationPath: fakeValidProject,
						CICDCatalog:     new(true),
						MirrorIssues:    new(true),
					},
				},
				Groups: map[string]*MirroringOptions{
					fakeValidGroup: {
						DestinationPath: fakeValidGroup,
						CICDCatalog:     new(true),
						MirrorIssues:    new(true),
					},
				},
			},
			// no errors expected
			wantMsgs: nil,
		},
		{
			name: "ValidMappingWithOptionalFieldsOmitted",
			mapping: &MirrorMapping{
				Projects: map[string]*MirroringOptions{
					fakeValidProject: {
						DestinationPath: fakeValidProject,
					},
				},
				Groups: map[string]*MirroringOptions{
					fakeValidGroup: {
						DestinationPath: fakeValidGroup,
					},
				},
			},
			wantMsgs: nil,
		},
		{
			name: "InvalidMappingNoProjectsOrGroups",
			mapping: &MirrorMapping{
				Projects: map[string]*MirroringOptions{},
				Groups:   map[string]*MirroringOptions{},
			},
			wantMsgs: []string{
				"no projects or groups defined in the mapping",
			},
		},
		{
			name: "InvalidProjectMapping",
			mapping: &MirrorMapping{
				Projects: map[string]*MirroringOptions{
					"": {
						DestinationPath: "",
					},
				},
				Groups: map[string]*MirroringOptions{},
			},
			wantMsgs: []string{
				"invalid (empty) string in project mapping",
			},
		},
		{
			name: "InvalidGroupMapping",
			mapping: &MirrorMapping{
				Projects: map[string]*MirroringOptions{},
				Groups: map[string]*MirroringOptions{
					"": {
						DestinationPath: "",
					},
				},
			},
			wantMsgs: []string{
				"invalid (empty) string in group mapping",
			},
		},
		{
			name: "MultipleErrors",
			mapping: &MirrorMapping{
				Projects: map[string]*MirroringOptions{
					"": {
						DestinationPath: "",
					},
				},
				Groups: map[string]*MirroringOptions{
					"": {
						DestinationPath: "",
					},
				},
			},
			wantMsgs: []string{
				"invalid (empty) string in project mapping",
				"invalid (empty) string in group mapping",
			},
		},
	}

	for _, tt := range tests { //nolint:paralleltest // replaces the process-wide zap logger
		t.Run(tt.name, func(t *testing.T) {
			// check() logs every problem as it finds it; capture those logs.
			core, recorded := observer.New(zapcore.ErrorLevel)
			restore := zap.ReplaceGlobals(zap.New(core))
			defer restore()

			problems := tt.mapping.check()

			got := make([]string, 0, len(recorded.All()))
			for _, entry := range recorded.All() {
				got = append(got, strings.TrimPrefix(entry.Message, "invalid mirror mapping: "))
			}

			if problems != len(tt.wantMsgs) {
				t.Errorf("check() problems = %d, want %d", problems, len(tt.wantMsgs))
			}
			if !slices.Equal(got, tt.wantMsgs) {
				t.Errorf("check() logged = %v, want %v", got, tt.wantMsgs)
			}
		})
	}
}

func TestCheckLeavesOmittedVisibilityUnset(t *testing.T) {
	t.Parallel()

	mapping := &MirrorMapping{
		Projects: map[string]*MirroringOptions{
			fakeValidProject: {
				DestinationPath: fakeValidProject,
			},
		},
		Groups: map[string]*MirroringOptions{
			fakeValidGroup: {
				DestinationPath: fakeValidGroup,
			},
		},
	}

	if problems := mapping.check(); problems != 0 {
		t.Fatalf("expected no problems, got %d", problems)
	}

	if got := mapping.Projects[fakeValidProject].Visibility; got != nil {
		t.Errorf("expected the project visibility to stay unset, got %q", *got)
	}
	if got := mapping.Groups[fakeValidGroup].Visibility; got != nil {
		t.Errorf("expected the group visibility to stay unset, got %q", *got)
	}
}

func TestVisibilityFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		option *string
		source gitlab.VisibilityValue
		want   gitlab.VisibilityValue
	}{
		{nil, gitlab.PrivateVisibility, gitlab.PrivateVisibility},
		{nil, gitlab.InternalVisibility, gitlab.InternalVisibility},
		{nil, "", gitlab.PrivateVisibility},
		{new("public"), gitlab.PrivateVisibility, gitlab.PublicVisibility},
		{new("private"), gitlab.PublicVisibility, gitlab.PrivateVisibility},
	}

	for _, test := range tests {
		options := &MirroringOptions{Visibility: test.option}
		if got := options.VisibilityFor(test.source); got != test.want {
			t.Errorf("VisibilityFor(%q) with option %v = %q, want %q", test.source, test.option, got, test.want)
		}
	}
}
