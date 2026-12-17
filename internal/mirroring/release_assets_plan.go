package mirroring

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

const (
	// releaseAssetExternal links point outside of the source project: they are copied unchanged.
	releaseAssetExternal releaseAssetKind = iota
	// releaseAssetGenericPackage links point to a generic package file of the source instance:
	// the file is republished under the same package name, version and file name.
	releaseAssetGenericPackage
	// releaseAssetInstanceFile links point to any other file of the source instance:
	// the file is stored in the releaseAssetsPackageName generic package.
	releaseAssetInstanceFile
)

const (
	// versionDigestSeparator and versionDigestBytes shape the digest suffix of a
	// release asset version.
	versionDigestSeparator = "+"
	versionDigestBytes     = 8
)

// genericPackageFile identifies a file of a generic package.
type genericPackageFile struct {
	ProjectID string
	Name      string
	Version   string
	FileName  string
}

// releaseAssetPlan describes how a single source release link is mirrored.
type releaseAssetPlan struct {
	Link      *gitlab.ReleaseLink
	SourceURL *url.URL
	// SourceProject owns the file at SourceURL.
	SourceProject   *gitlab.Project
	Package         genericPackageFile
	DirectAssetPath string
	Kind            releaseAssetKind
}

// String describes what mirroring the asset does, for the dry run output.
func (p *releaseAssetPlan) String() string {
	switch p.Kind {
	case releaseAssetGenericPackage:
		return fmt.Sprintf("generic package file %s/%s/%s copied to the destination package registry (if it is missing there or its checksum differs; its copies are deleted if it no longer exists on the source)", p.Package.Name, p.Package.Version, p.Package.FileName)
	case releaseAssetInstanceFile:
		return fmt.Sprintf("file copied to the destination package registry as %s/%s/%s (if the link does not already exist, or still points to the source file)", p.Package.Name, p.Package.Version, p.Package.FileName)
	case releaseAssetExternal:
		return "external link copied unchanged (if the link does not already exist)"
	default:
		return "unknown asset kind"
	}
}

// pointsToSourceFile reports whether link, a destination release link, points to
// the source instance file of the plan instead of a destination copy.
func (p *releaseAssetPlan) pointsToSourceFile(link *gitlab.ReleaseLink) bool {
	return p.Kind == releaseAssetInstanceFile && link.URL == p.Link.URL
}

// instanceRootURL returns the web root of the instance behind client (its API base
// URL without the trailing api/v4/), always ending with a slash.
func instanceRootURL(client *gitlab.Client) *url.URL {
	root := client.BaseURL()
	root.Path = strings.TrimSuffix(strings.TrimSuffix(root.Path, "/"), "/api/v4") + "/"
	root.RawPath = ""
	root.RawQuery = ""
	root.Fragment = ""

	return root
}

// instanceRelativePath returns the escaped path of link relative to the instance
// root, and whether link points to that instance at all.
func instanceRelativePath(root, link *url.URL) (string, bool) {
	if !strings.EqualFold(root.Host, link.Host) {
		return "", false
	}

	linkPath := link.EscapedPath()
	rootPath := root.EscapedPath()

	if !strings.HasPrefix(linkPath, rootPath) {
		return "", false
	}

	return strings.TrimPrefix(linkPath, rootPath), true
}

// parseGenericPackagePath parses an escaped, instance relative path of the form
// api/v4/projects/:id/packages/generic/:name/:version/:file (the file name may
// span several segments).
func parseGenericPackagePath(relativePath string) (genericPackageFile, bool) {
	segments := strings.Split(relativePath, "/")
	if len(segments) < apiGenericPackagePathSegments ||
		segments[0] != "api" || segments[1] != "v4" || segments[2] != projectsSegment ||
		segments[4] != "packages" || segments[5] != "generic" {
		return genericPackageFile{}, false
	}

	// Keep :id and everything from :name on, dropping the fixed packages/generic segments.
	components := slices.Concat(segments[3:4], segments[6:])

	unescaped := make([]string, 0, len(components))
	for _, segment := range components {
		value, err := url.PathUnescape(segment)
		if err != nil || value == "" {
			return genericPackageFile{}, false
		}

		unescaped = append(unescaped, value)
	}

	return genericPackageFile{
		ProjectID: unescaped[0],
		Name:      unescaped[1],
		Version:   unescaped[2],
		FileName:  strings.Join(unescaped[3:], "/"),
	}, true
}

// directAssetPath extracts the direct asset path (e.g. "/binaries/app") from a link
// direct_asset_url. GitLab answers the link URL itself when no direct asset path is
// set, in which case an empty string is returned.
func directAssetPath(link *gitlab.ReleaseLink) string {
	_, afterReleases, found := strings.Cut(link.DirectAssetURL, releasesPathMarker)
	if !found {
		return ""
	}

	_, assetPath, found := strings.Cut(afterReleases, releaseDownloadsMarker)
	if !found || assetPath == "" {
		return ""
	}

	return "/" + assetPath
}

// sanitizePackageComponent replaces every character GitLab refuses in a generic
// package version or file name with a dash, and removes consecutive dots.
//
//proof:releases/package-component-safe
func sanitizePackageComponent(value string) string {
	sanitized := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '.', r == '_', r == '-', r == '+', r == '~':
			return r
		default:
			return '-'
		}
	}, value)

	for strings.Contains(sanitized, "..") {
		sanitized = strings.ReplaceAll(sanitized, "..", ".")
	}

	return strings.Trim(sanitized, ".")
}

// releaseAssetVersion returns the generic package version used to store the
// assets of the release tagged tagName. Distinct tags get distinct versions: a
// tag that is not a valid version, or that reads like a suffixed one, is
// sanitized and suffixed with a digest of the tag.
//
//proof:releases/versions-are-distinct
func releaseAssetVersion(tagName string) string {
	version := sanitizePackageComponent(tagName)
	if version == tagName && version != "" && !hasVersionDigest(version) {
		return version
	}

	if version == "" {
		version = defaultReleaseAssetVersion
	}

	digest := sha256.Sum256([]byte(tagName))

	return version + versionDigestSeparator + hex.EncodeToString(digest[:versionDigestBytes])
}

// hasVersionDigest reports whether version ends like a suffixed version.
func hasVersionDigest(version string) bool {
	index := len(version) - len(versionDigestSeparator) - hex.EncodedLen(versionDigestBytes)
	if index < 0 || !strings.HasPrefix(version[index:], versionDigestSeparator) {
		return false
	}

	_, err := hex.DecodeString(version[index+len(versionDigestSeparator):])

	return err == nil
}

// releaseAssetBaseFileName picks the file name an instance file is stored under:
// the last element of its direct asset path, or of its URL, or its link name.
func releaseAssetBaseFileName(plan *releaseAssetPlan) string {
	candidates := []string{path.Base(plan.DirectAssetPath), path.Base(plan.SourceURL.Path), plan.Link.Name}
	for _, candidate := range candidates {
		if fileName := sanitizePackageComponent(candidate); fileName != "" && fileName != "-" {
			return fileName
		}
	}

	return defaultReleaseAssetFileName
}

// claimFileName adds to used, and returns, name prefixed with linkID as many
// times as it takes not to be in used.
//
//proof:releases/file-names-are-unique
func claimFileName(used map[string]struct{}, name string, linkID int64) string {
	for {
		if _, taken := used[name]; !taken {
			used[name] = struct{}{}

			return name
		}

		name = fmt.Sprintf("%d-%s", linkID, name)
	}
}

// planReleaseAssets classifies every link of a source release.
// sourceRoot is the web root of the source instance (see instanceRootURL). A link
// to the instance that is not a file of sourceProject (see pathInProject) is
// external: its file is not copied.
//
// The files of links that are not a generic package are all stored in the same
// package version, so their file names must be unique: when several links share a
// file name, the one with the lowest ID keeps it and the others get their link ID
// as a prefix. Links added to the release later get higher IDs, so the files that
// were already mirrored keep their names across runs.
func planReleaseAssets(sourceRoot *url.URL, sourceProject *gitlab.Project, release *gitlab.Release) []*releaseAssetPlan {
	links := slices.DeleteFunc(slices.Clone(release.Assets.Links), func(link *gitlab.ReleaseLink) bool {
		return link == nil
	})
	slices.SortFunc(links, func(a, b *gitlab.ReleaseLink) int {
		return cmp.Compare(a.ID, b.ID)
	})

	plans := make([]*releaseAssetPlan, 0, len(links))
	usedFileNames := make(map[string]struct{}, len(links))

	for _, link := range links {
		plan := &releaseAssetPlan{Link: link, DirectAssetPath: directAssetPath(link), Kind: releaseAssetExternal}
		plans = append(plans, plan)

		linkURL, err := url.Parse(link.URL)
		if err != nil {
			continue
		}

		relativePath, onInstance := instanceRelativePath(sourceRoot, linkURL)
		if !onInstance || !pathInProject(relativePath, sourceProject) {
			continue
		}

		plan.SourceURL = linkURL
		plan.SourceProject = sourceProject

		if packageFile, ok := parseGenericPackagePath(relativePath); ok {
			plan.Kind = releaseAssetGenericPackage
			plan.Package = packageFile

			continue
		}

		fileName := claimFileName(usedFileNames, releaseAssetBaseFileName(plan), link.ID)

		plan.Kind = releaseAssetInstanceFile
		plan.Package = genericPackageFile{
			Name:     releaseAssetsPackageName,
			Version:  releaseAssetVersion(release.TagName),
			FileName: fileName,
		}
	}

	return plans
}
