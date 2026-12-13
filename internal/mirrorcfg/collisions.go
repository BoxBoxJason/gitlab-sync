package mirrorcfg

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// destinationClaim is a mapping entry asking for a destination path.
type destinationClaim struct {
	entryType   string
	source      string
	destination string
	configured  bool
}

// compareClaims orders the configured entries first, then by type and source.
func compareClaims(first, second destinationClaim) int {
	if first.configured != second.configured {
		if first.configured {
			return -1
		}

		return 1
	}

	return cmp.Or(cmp.Compare(first.entryType, second.entryType), cmp.Compare(first.source, second.source))
}

// DropCollidingDestinations removes the entries whose destination path another
// entry already has, project or group, and returns an error for each. GitLab
// paths ignore case. The entries of configuredProjects and configuredGroups,
// the ones the mapping file lists, win over those discovered in a group.
//
//proof:mapping/destinations-are-injective
func (m *MirrorMapping) DropCollidingDestinations(configuredProjects, configuredGroups map[string]struct{}) []error {
	m.muProjects.Lock()
	defer m.muProjects.Unlock()

	m.muGroups.Lock()
	defer m.muGroups.Unlock()

	claims := append(claimsOf(ProjectType, m.Projects, configuredProjects), claimsOf(GroupType, m.Groups, configuredGroups)...)
	slices.SortFunc(claims, compareClaims)

	var errs []error

	owners := make(map[string]destinationClaim, len(claims))

	for _, claim := range claims {
		key := strings.ToLower(claim.destination)

		owner, taken := owners[key]
		if !taken {
			owners[key] = claim

			continue
		}

		errs = append(errs, fmt.Errorf("not mirroring %s %q: its destination path %q is the one of %s %q", claim.entryType, claim.source, claim.destination, owner.entryType, owner.source))

		if claim.entryType == ProjectType {
			delete(m.Projects, claim.source)
		} else {
			delete(m.Groups, claim.source)
		}
	}

	return errs
}

// claimsOf returns the claims of entries, of type entryType.
func claimsOf(entryType string, entries map[string]*MirroringOptions, configured map[string]struct{}) []destinationClaim {
	claims := make([]destinationClaim, 0, len(entries))

	for _, source := range slices.Sorted(maps.Keys(entries)) {
		if entries[source] == nil {
			continue
		}

		_, listed := configured[source]
		claims = append(claims, destinationClaim{entryType: entryType, source: source, destination: entries[source].DestinationPath, configured: listed})
	}

	return claims
}
