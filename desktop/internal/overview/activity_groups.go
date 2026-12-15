package overview

import (
	"slices"

	"github.com/webkaz-labs/kagikae/desktop/internal/activity"
)

type activitySessionGroup struct {
	projection activity.Projection
	children   []activitySessionGroup
}

func (g activitySessionGroup) hasInputRequest() bool {
	return slices.ContainsFunc(g.projection.Rows, func(row activity.Row) bool { return row.Kind == activity.InputRequest }) ||
		slices.ContainsFunc(g.children, activitySessionGroup.hasInputRequest)
}

// rowFailed reports a tool error or a nonzero exit code.
func rowFailed(row activity.Row) bool {
	return row.Result != nil && (row.Result.ToolError || row.Result.ExitCode != nil && *row.Result.ExitCode != 0)
}

// needsAttention reports that the session itself holds a recorded input
// request or a failed action.
func projectionNeedsAttention(p activity.Projection) bool {
	return slices.ContainsFunc(p.Rows, func(row activity.Row) bool { return row.Kind == activity.InputRequest || rowFailed(row) })
}

// needsAttention reports the same for the session or any descendant.
func (g activitySessionGroup) needsAttention() bool {
	return projectionNeedsAttention(g.projection) || slices.ContainsFunc(g.children, activitySessionGroup.needsAttention)
}

// sortAttentionFirst moves the groups that need attention ahead of the others,
// at every level, and keeps the source order within each side.
func sortAttentionFirst(groups []activitySessionGroup) {
	for i := range groups {
		sortAttentionFirst(groups[i].children)
	}
	slices.SortStableFunc(groups, func(a, b activitySessionGroup) int {
		switch x, y := a.needsAttention(), b.needsAttention(); {
		case x == y:
			return 0
		case x:
			return -1
		default:
			return 1
		}
	})
}

// firstAttention finds the first session, in display order, that itself holds
// a request or a failure, with the ancestors a reader must open to see it.
func firstAttention(groups []activitySessionGroup, ancestors []activity.SessionRef) (activity.SessionRef, []activity.SessionRef, bool) {
	for _, g := range groups {
		ref := g.projection.Session.Ref
		if projectionNeedsAttention(g.projection) {
			return ref, ancestors, true
		}
		if target, path, ok := firstAttention(g.children, append(slices.Clone(ancestors), ref)); ok {
			return target, path, true
		}
	}
	return activity.SessionRef{}, nil, false
}

func (g activitySessionGroup) sharesPartialCoverage() bool {
	rows := g.projection.Rows
	return g.projection.Availability == activity.Partial && len(rows) > 0 &&
		projectedCoverage(rows[len(rows)-1]) &&
		!slices.ContainsFunc(rows[:len(rows)-1], func(row activity.Row) bool { return row.Kind == activity.Gap }) &&
		!slices.ContainsFunc(g.children, func(child activitySessionGroup) bool { return !child.sharesPartialCoverage() })
}

func groupActivitySessions(projections []activity.Projection) ([]activitySessionGroup, bool) {
	byRef := make(map[activity.SessionRef]int, len(projections))
	for i, p := range projections {
		if _, exists := byRef[p.Session.Ref]; exists {
			return nil, false
		}
		byRef[p.Session.Ref] = i
	}
	children := make([][]int, len(projections))
	var roots []int
	for i, p := range projections {
		if parent := p.Session.Parent; parent != nil {
			if index, exists := byRef[*parent]; exists {
				children[index] = append(children[index], i)
				continue
			}
		}
		roots = append(roots, i)
	}
	visited := make([]bool, len(projections))
	var collect func(int) activitySessionGroup
	collect = func(index int) activitySessionGroup {
		visited[index] = true
		group := activitySessionGroup{projection: projections[index]}
		for _, child := range children[index] {
			group.children = append(group.children, collect(child))
		}
		return group
	}
	var groups []activitySessionGroup
	for _, root := range roots {
		groups = append(groups, collect(root))
	}
	// A root walk cannot reach a cycle. Keep that component's sessions visible individually.
	for index, p := range projections {
		if !visited[index] {
			groups = append(groups, activitySessionGroup{projection: p})
		}
	}
	return groups, true
}

func activitySessionTrail(groups []activitySessionGroup, target activity.SessionRef, ancestors []activity.Session) []activity.Session {
	for _, group := range groups {
		session := group.projection.Session
		trail := append(ancestors, session)
		if session.Ref == target {
			return trail
		}
		if child := activitySessionTrail(group.children, target, trail); child != nil {
			return child
		}
	}
	return nil
}
