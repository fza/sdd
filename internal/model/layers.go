package model

import (
	"fmt"
	"slices"
	"strings"
)

// LayerMeaning is what entries at one layer are about: a definition that
// tells the layer from its neighbours, and an example.
type LayerMeaning struct {
	Layer      Layer
	Abbrev     string
	Definition string
	Example    string
}

var layerMeanings = []LayerMeaning{
	{LayerStrategic, "stg", "why the work exists and where it heads", "serve small teams first"},
	{LayerConceptual, "cpt", "the approach, its core ideas and boundaries", "entries are immutable"},
	{LayerTactical, "tac", "how one part behaves, its rules and structure", "the parser rejects empty input"},
	{LayerOperational, "ops", "one work step or task", "rename a flag, bump a dependency, run a migration"},
	{LayerProcess, "prc", "how we work, conventions and review rules", "every release gets a review"},
}

// LayerMeanings returns every layer's meaning, strategic first.
func LayerMeanings() []LayerMeaning {
	return slices.Clone(layerMeanings)
}

// LayerGuide renders each layer with its definition and example, one list
// item per layer.
func LayerGuide() string {
	lines := make([]string, len(layerMeanings))
	for i, m := range layerMeanings {
		lines[i] = fmt.Sprintf("- %s: %s (e.g. %s)", m.Layer, m.Definition, m.Example)
	}
	return strings.Join(lines, "\n")
}

// LayerGist renders each layer with its definition on one line.
func LayerGist() string {
	parts := make([]string, len(layerMeanings))
	for i, m := range layerMeanings {
		parts[i] = fmt.Sprintf("%s (%s)", m.Layer, m.Definition)
	}
	return strings.Join(parts, ", ")
}

func layerAbbrevs() map[Layer]string {
	abbrevs := make(map[Layer]string, len(layerMeanings))
	for _, m := range layerMeanings {
		abbrevs[m.Layer] = m.Abbrev
	}
	return abbrevs
}

func layersByAbbrev() map[string]Layer {
	layers := make(map[string]Layer, len(layerMeanings))
	for _, m := range layerMeanings {
		layers[m.Abbrev] = m.Layer
	}
	return layers
}
