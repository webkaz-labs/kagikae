package overview

import (
	"slices"

	"github.com/webkaz-labs/kagikae/prototypes/quota-desktop/internal/activity"
)

type activitySessionGroup struct {
	projection activity.Projection
	children   []activitySessionGroup
}

func (g activitySessionGroup) hasInputRequest() bool {
	return slices.ContainsFunc(g.projection.Rows, func(row activity.Row) bool { return row.Kind == activity.InputRequest }) ||
		slices.ContainsFunc(g.children, activitySessionGroup.hasInputRequest)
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
