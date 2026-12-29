package query

import "github.com/networkteam/sdd/internal/model"

// GatherResult is one graph check: the reads as run, the entries opened by
// ID in full, and the candidates placed as marked lines (model.PlaceLines)
// with the set-aside groups.
type GatherResult struct {
	Graph  *model.Graph
	Reads  []model.GroundingRead
	Corpus *model.CorpusMark
	// Found counts the candidates the reads found.
	Found int
	// Opened holds the entries opened by ID, every one in full.
	Opened   *ShowResult
	Lines    model.Lines
	SetAside []model.GatherSetAside
	// NoMeaningSearch marks a check that ran no search by meaning because the
	// project has no embedding model.
	NoMeaningSearch bool
	// Held reports whether the consumer already holds an entry in full that
	// the serve did not open by ID: it prints as a pointer with the brief and
	// the way back. Nil holds nothing, as the CLI serves. Served records a
	// body served in full.
	Held   func(id, hash string) bool
	Served func(id, hash, body string)
}
