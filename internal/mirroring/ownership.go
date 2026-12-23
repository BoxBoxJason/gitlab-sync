package mirroring

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-sync/internal/mirrorcfg"
	"github.com/boxboxjason/gitlab-sync/pkg/helpers"
)

// owned holds the destination groups and projects the user running gitlab-sync
// is known to be a direct owner of, by path (see prefetchGroupOwnership and
// prefetchProjects).
type owned struct {
	paths map[string]struct{}
	mu    sync.RWMutex
}

func (o *owned) has(kind, path string) bool {
	o.mu.RLock()
	defer o.mu.RUnlock()

	_, ok := o.paths[kind+":"+path]

	return ok
}

func (o *owned) add(kind, path string) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.paths == nil {
		o.paths = make(map[string]struct{})
	}

	o.paths[kind+":"+path] = struct{}{}
}

const (
	ownedProject = "project"
	ownedGroup   = "group"
)

// prefetchGroupOwnership reads through the GraphQL API the direct owners of the
// destination groups that claim_ownership applies to, 50 per query.
// ClaimOwnershipToGroup then skips the ones the user already directly owns,
// instead of writing the membership again on every run. The projects are read
// along with their other details (see prefetchProjects).
//
// A failure only costs the shortcut: the ownership is claimed as without it.
func (g *GitlabInstance) prefetchGroupOwnership(mirrorMapping *mirrorcfg.MirrorMapping) {
	var groupIDs []string

	for _, options := range mirrorMapping.GroupsSnapshot() {
		if !helpers.Deref(options.ClaimOwnership, false) {
			continue
		}

		if group := g.GetGroup(options.DestinationPath); group != nil {
			groupIDs = append(groupIDs, "gid://gitlab/Group/"+strconv.FormatInt(group.ID, 10))
		}
	}

	slices.Sort(groupIDs)

	for chunk := range slices.Chunk(groupIDs, graphQLPathsPerQuery) {
		data, err := graphQLQuery[groupOwnersData](g, groupOwnersQuery, map[string]any{"ids": chunk})
		if err != nil {
			zap.L().Debug("Could not read the owners of the destination groups, claiming their ownership anyway", zap.Error(err))

			return
		}

		for _, group := range data.Groups.Nodes {
			if g.ownedBy(&group.Members) {
				g.discovery.owned.add(ownedGroup, group.FullPath)
			}
		}
	}
}

// groupOwnersQuery reads the direct owners of groups.
const groupOwnersQuery = `query($ids: [ID!]) {
  groups(ids: $ids, first: 50) {
    nodes { fullPath members: groupMembers(relations: [DIRECT], accessLevels: [OWNER], first: 100) { pageInfo { hasNextPage } nodes { user { id } } } }
  }
}`

type groupOwnersData struct {
	Groups ownersPage `json:"groups"`
}

type ownersPage struct {
	Nodes []namespaceOwners `json:"nodes"`
}

// namespaceOwners is a page of the direct owners of a group or project.
type namespaceOwners struct {
	FullPath string      `json:"fullPath"`
	Members  membersPage `json:"members"`
}

type membersPage struct {
	Nodes    []member        `json:"nodes"`
	PageInfo graphQLPageInfo `json:"pageInfo"`
}

type member struct {
	User *memberUser `json:"user"`
}

type memberUser struct {
	ID string `json:"id"`
}

// ownedBy tells whether the user running gitlab-sync is among the owners. Not
// finding it in the first page of a longer list is not conclusive, but only
// costs a membership write.
func (g *GitlabInstance) ownedBy(owners *membersPage) bool {
	userID := fmt.Sprintf("gid://gitlab/User/%d", g.UserID)

	return slices.ContainsFunc(owners.Nodes, func(m member) bool { return m.User != nil && m.User.ID == userID })
}

// ClaimOwnershipToProject makes the authenticated user a direct owner of the project (see claimOwnership).
func (g *GitlabInstance) ClaimOwnershipToProject(project *gitlab.Project) error {
	accessLevel := new(gitlab.OwnerPermissions)

	return g.claimOwnership(ownedProject, project.PathWithNamespace, func() error {
		_, _, err := g.Gitlab.ProjectMembers.EditProjectMember(project.ID, g.UserID, &gitlab.EditProjectMemberOptions{AccessLevel: accessLevel})

		return err //nolint:wrapcheck // wrapped by claimOwnership
	}, func() error {
		_, _, err := g.Gitlab.ProjectMembers.AddProjectMember(project.ID, &gitlab.AddProjectMemberOptions{UserID: &g.UserID, AccessLevel: accessLevel})

		return err //nolint:wrapcheck // wrapped by claimOwnership
	})
}

// ClaimOwnershipToGroup makes the authenticated user a direct owner of the group (see claimOwnership).
func (g *GitlabInstance) ClaimOwnershipToGroup(group *gitlab.Group) error {
	accessLevel := new(gitlab.OwnerPermissions)

	return g.claimOwnership(ownedGroup, group.FullPath, func() error {
		_, _, err := g.Gitlab.GroupMembers.EditGroupMember(group.ID, g.UserID, &gitlab.EditGroupMemberOptions{AccessLevel: accessLevel})

		return err //nolint:wrapcheck // wrapped by claimOwnership
	}, func() error {
		_, _, err := g.Gitlab.GroupMembers.AddGroupMember(group.ID, &gitlab.AddGroupMemberOptions{UserID: &g.UserID, AccessLevel: accessLevel})

		return err //nolint:wrapcheck // wrapped by claimOwnership
	})
}

// claimOwnership promotes the direct membership of the user with edit, and
// creates it with add when there is none: adding a member does not change the
// access level of an existing one. It writes nothing when the user is known to be
// a direct owner already. kind is ownedProject or ownedGroup.
func (g *GitlabInstance) claimOwnership(kind, path string, edit, add func() error) error {
	if g.discovery.owned.has(kind, path) {
		zap.L().Debug("Already a direct owner of the "+kind, zap.String(kind, path), zap.Int64("userID", g.UserID))

		return nil
	}

	zap.L().Debug("Claiming ownership of "+kind, zap.String(kind, path), zap.Int64("userID", g.UserID))

	editErr := edit()
	if editErr != nil {
		addErr := add()
		if addErr != nil {
			return fmt.Errorf("failed to add or promote user as owner of %s %s: %w", kind, path, errors.Join(editErr, addErr))
		}
	}

	zap.L().Info("Successfully claimed ownership of "+kind, zap.String(kind, path))

	return nil
}
