package model

import (
	"cmp"
	"slices"
)

// gatherFusionK is the constant of the reciprocal rank fusion over a
// check's searches, the one `sdd search` fuses its hybrid mode with.
const gatherFusionK = 60

// OrderGatherCandidates puts a check's candidates in their merged order. An
// entry a search found ranks by reciprocal rank fusion over the ranks the
// searches gave it; the entries no search found, a topic listing's alone,
// follow by falling similarity to the draft, those without one last. Within
// equal places an entry one reference hop from an entry the draft references
// comes first and an entry of kind done last, the rest in the order given.
// Links and entry dates change no place beyond that.
func OrderGatherCandidates(g *Graph, candidates []*Entry, reads []GroundingRead, similarity map[string]float64, references []string) []*Entry {
	fused := map[string]float64{}
	for _, read := range reads {
		if read.Mode != GroundingSemantic && read.Mode != GroundingKeyword {
			continue
		}
		for rank, id := range read.IDs {
			fused[id] += 1 / float64(gatherFusionK+rank+1)
		}
	}
	near := refNeighbours(g, references)
	ordered := slices.Clone(candidates)
	slices.SortStableFunc(ordered, func(a, b *Entry) int {
		x, y := a.ID, b.ID
		fusedX, searchedX := fused[x]
		fusedY, searchedY := fused[y]
		if c := cmp.Compare(rankLast(!searchedX), rankLast(!searchedY)); c != 0 {
			return c
		}
		if searchedX && fusedX != fusedY {
			return cmp.Compare(fusedY, fusedX)
		}
		if !searchedX {
			similarX, knownX := similarity[x]
			similarY, knownY := similarity[y]
			if c := cmp.Compare(rankLast(!knownX), rankLast(!knownY)); c != 0 {
				return c
			}
			if similarX != similarY {
				return cmp.Compare(similarY, similarX)
			}
		}
		if c := cmp.Compare(rankLast(!near[x]), rankLast(!near[y])); c != 0 {
			return c
		}
		if c := cmp.Compare(rankLast(a.Kind == KindDone), rankLast(b.Kind == KindDone)); c != 0 {
			return c
		}
		return 0
	})
	return ordered
}

// refNeighbours returns ids and the entries one refs, closes or supersedes
// step from any of them, in either direction.
func refNeighbours(g *Graph, ids []string) map[string]bool {
	near := map[string]bool{}
	for _, id := range ids {
		near[id] = true
		neighbours := slices.Concat(g.RefsTo[id], g.ClosedBy[id], g.SupersededBy[id])
		if e := g.ByID[id]; e != nil {
			neighbours = slices.Concat(neighbours, RefIDs(e.Refs), e.Closes, e.Supersedes)
		}
		for _, neighbour := range neighbours {
			near[neighbour] = true
		}
	}
	return near
}

func rankLast(last bool) int {
	if last {
		return 1
	}
	return 0
}

// Unsearched returns the IDs of the candidates no search of reads found:
// those whose place in the merged order their similarity to the draft sets.
func Unsearched(candidates []*Entry, reads []GroundingRead) []string {
	searched := map[string]bool{}
	for _, read := range reads {
		if read.Mode == GroundingSemantic || read.Mode == GroundingKeyword {
			for _, id := range read.IDs {
				searched[id] = true
			}
		}
	}
	var out []string
	for _, candidate := range candidates {
		if !searched[candidate.ID] {
			out = append(out, candidate.ID)
		}
	}
	return out
}
