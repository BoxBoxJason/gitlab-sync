package mirroring

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

const (
	// apiProjectPathSegments is the minimum number of segments of an API path
	// below a project: api/v4/projects/:id/:resource.
	apiProjectPathSegments = 5
	// uploadsProjectPathSegments is the minimum number of segments of an upload
	// path by project ID: -/project/:id/uploads/:file.
	uploadsProjectPathSegments = 5
	// apiProjectDepth is the number of segments leading to the project of an API path.
	apiProjectDepth = 3
	// jobResourceDepth is where "artifacts" sits at the latest in a jobs path.
	jobResourceDepth    = 3
	projectsSegment     = "projects"
	uploadsSegment      = "uploads"
	jobArtifactsSegment = "artifacts"
)

// downloadScopeKey is the request context key of the predicate telling which
// URLs of the instance a download may send the token to.
type downloadScopeKey struct{}

// withDownloadScope returns a context whose redirects keep the instance token
// only on the URLs inProject accepts (see stripTokenOnCrossHostRedirect).
func withDownloadScope(ctx context.Context, root *url.URL, project *gitlab.Project) context.Context {
	return context.WithValue(ctx, downloadScopeKey{}, func(target *url.URL) bool {
		relativePath, onInstance := instanceRelativePath(root, target)

		return onInstance && pathInProject(relativePath, project)
	})
}

// pathInProject tells whether the escaped, instance relative path serves a file
// of project: an API path of its packages, uploads, repository or job
// artifacts, or a web path of its uploads or file routes. A path holding "." or
// ".." elements is in no project.
//
//proof:credentials/download-stays-in-project
func pathInProject(relativePath string, project *gitlab.Project) bool {
	segments, ok := unescapedSegments(relativePath)
	if !ok {
		return false
	}

	return segmentsInProject(segments, project)
}

// segmentsInProject matches unescaped path segments against the routes of project.
//
//proof:credentials/download-stays-in-project
func segmentsInProject(segments []string, project *gitlab.Project) bool {
	projectID := strconv.FormatInt(project.ID, 10)
	isProject := func(id string) bool {
		return id == projectID || strings.EqualFold(id, project.PathWithNamespace)
	}

	switch {
	case len(segments) >= apiProjectPathSegments && slices.Equal(segments[:apiProjectDepth], []string{"api", "v4", projectsSegment}):
		return isProject(segments[3]) && isProjectFileResource(segments[4:])
	case len(segments) >= uploadsProjectPathSegments && segments[0] == "-" && segments[1] == "project":
		return segments[2] == projectID && segments[3] == uploadsSegment
	default:
		return isProjectWebFile(segments, project.PathWithNamespace)
	}
}

// unescapedSegments splits and unescapes relativePath, and reports whether it is
// free of "." and ".." elements, escaped ones included.
//
//proof:credentials/download-stays-in-project
func unescapedSegments(relativePath string) ([]string, bool) {
	segments := strings.Split(relativePath, "/")

	for index, segment := range segments {
		value, err := url.PathUnescape(segment)
		if err != nil || slices.ContainsFunc(strings.Split(value, "/"), isDotElement) {
			return nil, false
		}

		segments[index] = value
	}

	return segments, true
}

func isDotElement(element string) bool {
	return element == "." || element == ".."
}

// isProjectFileResource tells whether resource, the part of an API path below a
// project, serves files.
func isProjectFileResource(resource []string) bool {
	switch resource[0] {
	case "packages", uploadsSegment, "repository":
		return true
	case "jobs":
		// jobs/:job_id/artifacts and jobs/artifacts/:ref
		return slices.Contains(resource[1:min(len(resource), jobResourceDepth)], jobArtifactsSegment)
	default:
		return false
	}
}

// isProjectWebFile tells whether segments are a web path serving a file of the
// project at projectPath.
func isProjectWebFile(segments []string, projectPath string) bool {
	depth := strings.Count(projectPath, "/") + 1
	if len(segments) <= depth+1 || !strings.EqualFold(strings.Join(segments[:depth], "/"), projectPath) {
		return false
	}

	rest := segments[depth:]
	if rest[0] == uploadsSegment {
		return true
	}

	return rest[0] == "-" && slices.Contains([]string{"jobs", "package_files", "releases", "archive", "raw", "blob"}, rest[1])
}
