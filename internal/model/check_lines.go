package model

import (
	"cmp"
	"slices"
)

// The limits of a graph check: the first FallbackMarks lines show as likely
// bearing, of the rest DoubtLines show as lines with their marks, then up to
// LowerLines by their first summary sentence alone, and what is left is
// counted.
const (
	FallbackMarks = 5
	DoubtLines    = 100
	LowerLines    = 300
)

// Line is one entry a reading lists. Marked lines are likely bearing and owe
// an answer. Hop is one reference step from an entry the draft references.
type Line struct {
	Entry  *Entry
	Marked bool
	Hop    bool
}

// Lines is a placed reading: the lines marked as likely bearing, the lines in
// doubt, the lower ranks and the counted IDs past them.
type Lines struct {
	Bearing []Line
	Doubt   []Line
	Lower   []Line
	Counted []string
}

// Shown returns the IDs of the bearing and doubt lines: what the reading
// showed, lower ranks and counts left out.
func (l Lines) Shown() []string {
	var ids []string
	for _, line := range slices.Concat(l.Bearing, l.Doubt) {
		ids = append(ids, line.Entry.ID)
	}
	return ids
}

// MarkedIDs returns the IDs of the bearing lines.
func (l Lines) MarkedIDs() []string {
	var ids []string
	for _, line := range l.Bearing {
		ids = append(ids, line.Entry.ID)
	}
	return ids
}

// PlaceLines places candidates in their order, done entries last: the first
// marks as likely bearing, the rest in doubt under the limits of DoubtLines
// and LowerLines. hops names the entries one reference step from the draft's
// (RefHops).
func PlaceLines(candidates []*Entry, hops map[string]bool, marks int) Lines {
	ordered := slices.Clone(candidates)
	slices.SortStableFunc(ordered, func(a, b *Entry) int {
		return cmp.Compare(rankLast(a.Kind == KindDone), rankLast(b.Kind == KindDone))
	})

	var placed Lines
	for i, entry := range ordered {
		line := Line{Entry: entry, Marked: i < marks, Hop: hops[entry.ID]}
		switch {
		case line.Marked:
			placed.Bearing = append(placed.Bearing, line)
		case len(placed.Doubt) < DoubtLines:
			placed.Doubt = append(placed.Doubt, line)
		case len(placed.Lower) < LowerLines:
			placed.Lower = append(placed.Lower, line)
		default:
			placed.Counted = append(placed.Counted, entry.ID)
		}
	}
	return placed
}

// RefHops returns the entries one reference step from targets: those a
// target references and those referencing a target.
func RefHops(g *Graph, targets []string) map[string]bool {
	refs := map[string]bool{}
	for _, id := range targets {
		if target := g.ByID[id]; target != nil {
			for _, ref := range target.Refs {
				refs[ref.ID] = true
			}
		}
		for _, other := range g.RefsTo[id] {
			refs[other] = true
		}
	}
	return refs
}

// NewerRefiner returns the newest live entry that refines id and is newer
// than it, empty when none does.
func NewerRefiner(g *Graph, id string) string {
	e := g.ByID[id]
	if e == nil {
		return ""
	}
	newest := ""
	for _, other := range g.RefsTo[id] {
		refiner := g.ByID[other]
		if refiner == nil || !refiner.Time.After(e.Time) || len(g.SupersededBy[other]) > 0 || len(g.ClosedBy[other]) > 0 {
			continue
		}
		refines := slices.ContainsFunc(refiner.Refs, func(ref Ref) bool { return ref.ID == id && ref.Kind == RefKindRefines })
		if refines && (newest == "" || refiner.Time.After(g.ByID[newest].Time)) {
			newest = other
		}
	}
	return newest
}
