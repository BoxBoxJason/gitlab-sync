package mirroring

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"
)

const (
	// legacyUploadTailSegments is the number of segments of a web upload path
	// from "uploads" on: uploads/:secret/:file.
	legacyUploadTailSegments = 3
	// minProjectPathSegments is the number of segments of the shortest project
	// full path: namespace/project.
	minProjectPathSegments = 2
	apiSegment             = "api"
	apiVersionSegment      = "v4"
)

// projectPathSpan locates a project full path among the escaped segments of an
// instance relative path: it is held by segments[start:end].
type projectPathSpan struct {
	fullPath   string
	start, end int
}

// releaseAssetSource locates the files of the mirrored source project that
// release links point to.
type releaseAssetSource struct {
	project *gitlab.Project
	// root is the web root of the source instance, as configured (see instanceRootURL).
	root *url.URL
	// formerPaths are the former full paths of project, lowercased, that the
	// source instance redirects to it.
	formerPaths map[string]struct{}
}

// newReleaseAssetSource returns the locator of the files of project on the
// instance whose web root is root, without former paths.
func newReleaseAssetSource(root *url.URL, project *gitlab.Project) *releaseAssetSource {
	return &releaseAssetSource{project: project, root: root, formerPaths: make(map[string]struct{})}
}

// releaseAssetSource returns the locator of the files of project on this
// instance, with the former paths of project the links of releases use.
func (g *GitlabInstance) releaseAssetSource(project *gitlab.Project, releases []*gitlab.Release) *releaseAssetSource {
	source := newReleaseAssetSource(instanceRootURL(g.Gitlab), project)

	for candidate := range source.formerPathCandidates(releases) {
		if g.redirectedProjectID(candidate) == project.ID {
			zap.L().Debug("Release links use a former path of the project", zap.String("path", candidate), zap.String(RoleSource, project.PathWithNamespace))

			source.formerPaths[candidate] = struct{}{}
		}
	}

	return source
}

// projectFile returns the URL to download the file link points to, and its
// escaped path relative to root, when that file belongs to the project. A link
// through a former path of the project is rewritten to its current path.
func (s *releaseAssetSource) projectFile(link *url.URL) (*url.URL, string, bool) {
	relativePath, onInstance := instanceRelativePath(s.root, link)
	if !onInstance {
		return nil, "", false
	}

	if !pathInProject(relativePath, s.project) {
		relativePath = s.currentPath(relativePath)
		if !pathInProject(relativePath, s.project) {
			return nil, "", false
		}
	}

	fileURL, err := s.root.Parse("./" + relativePath)
	if err != nil {
		return nil, "", false
	}

	fileURL.RawQuery = link.RawQuery

	return fileURL, relativePath, true
}

// currentPath rewrites the escaped, instance relative path of a file reached
// through a former path of the project to reach it through the project ID (API
// routes) or its current path (web routes). Other paths are returned unchanged.
func (s *releaseAssetSource) currentPath(relativePath string) string {
	segments := strings.Split(relativePath, "/")

	span, ok := projectPathSegments(segments)
	if !ok {
		return relativePath
	}

	if _, former := s.formerPaths[strings.ToLower(span.fullPath)]; !former {
		return relativePath
	}

	var current []string
	if span.start == apiProjectDepth {
		current = []string{strconv.FormatInt(s.project.ID, 10)}
	} else {
		for segment := range strings.SplitSeq(s.project.PathWithNamespace, "/") {
			current = append(current, url.PathEscape(segment))
		}
	}

	return strings.Join(slices.Concat(segments[:span.start], current, segments[span.end:]), "/")
}

// formerPathCandidates returns the project full paths, lowercased, that the
// links of releases to the source instance use outside of the project.
func (s *releaseAssetSource) formerPathCandidates(releases []*gitlab.Release) map[string]struct{} {
	candidates := make(map[string]struct{})

	for _, release := range releases {
		if release == nil {
			continue
		}

		for _, link := range release.Assets.Links {
			if link == nil {
				continue
			}

			linkURL, err := url.Parse(link.URL)
			if err != nil {
				continue
			}

			relativePath, onInstance := instanceRelativePath(s.root, linkURL)
			if !onInstance || pathInProject(relativePath, s.project) {
				continue
			}

			span, ok := projectPathSegments(strings.Split(relativePath, "/"))
			if ok && !strings.EqualFold(span.fullPath, s.project.PathWithNamespace) {
				candidates[strings.ToLower(span.fullPath)] = struct{}{}
			}
		}
	}

	return candidates
}

// projectPathSegments finds the project full path in the escaped segments of an
// instance relative path: the :id of an API route that is not a numeric ID, or
// what precedes the "-" of a web route or the uploads/:secret/:file of a web
// upload. The full path is unescaped.
func projectPathSegments(segments []string) (projectPathSpan, bool) {
	var span projectPathSpan

	switch {
	case len(segments) > apiProjectDepth+1 && slices.Equal(segments[:apiProjectDepth], []string{apiSegment, apiVersionSegment, projectsSegment}):
		span.start, span.end = apiProjectDepth, apiProjectDepth+1
	case slices.Contains(segments, "-"):
		span.end = slices.Index(segments, "-")
	case len(segments) > legacyUploadTailSegments && segments[len(segments)-legacyUploadTailSegments] == uploadsSegment:
		span.end = len(segments) - legacyUploadTailSegments
	default:
		return projectPathSpan{}, false
	}

	fullPath, err := url.PathUnescape(strings.Join(segments[span.start:span.end], "/"))
	if err != nil || strings.Count(fullPath, "/") < minProjectPathSegments-1 {
		return projectPathSpan{}, false
	}

	_, err = strconv.ParseInt(fullPath, 10, 64)
	if err == nil {
		return projectPathSpan{}, false
	}

	span.fullPath = fullPath

	return span, true
}

// redirectedProjectID returns the ID of the project the instance redirects the
// project full path fullPath to, as it does for the former paths of a renamed or
// moved project, or 0 when it does not redirect it.
func (g *GitlabInstance) redirectedProjectID(fullPath string) int64 {
	ctx := context.WithValue(context.Background(), keepRedirectKey{}, struct{}{})

	_, response, err := g.Gitlab.Projects.GetProject(fullPath, nil, gitlab.WithContext(ctx))
	if err == nil || response == nil || !isRedirect(response.StatusCode) {
		return 0
	}

	location, err := response.Location()
	if err != nil {
		return 0
	}

	segments := strings.Split(strings.Trim(location.Path, "/"), "/")
	if len(segments) <= apiProjectDepth || !slices.Equal(segments[len(segments)-apiProjectDepth-1:len(segments)-1], []string{apiSegment, apiVersionSegment, projectsSegment}) {
		return 0
	}

	id, err := strconv.ParseInt(segments[len(segments)-1], 10, 64)
	if err != nil {
		return 0
	}

	return id
}
