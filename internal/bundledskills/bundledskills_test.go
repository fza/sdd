package bundledskills_test

import (
	"bytes"
	"testing"

	"github.com/networkteam/sdd/internal/bundledskills"
	"github.com/networkteam/sdd/internal/model"
)

// TestLoadShipsOnlyTheEngineSkill pins the v0.18.0 bundle shape (d-tac-ip1):
// one skill, `sdd`, opening the engine flow. The skill names no reference, so
// none ships with it; the locale vocabulary is engine data (d-cpt-xob).
func TestLoadShipsOnlyTheEngineSkill(t *testing.T) {
	for _, target := range model.KnownAgentTargets {
		b, err := bundledskills.Load(target)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		var paths []string
		for _, e := range b.Entries {
			if e.Skill != "sdd" {
				t.Errorf("%s: legacy skill %q still in the bundle", target, e.Skill)
			}
			paths = append(paths, e.RelPath)
		}
		want := []string{"SKILL.md"}
		if len(paths) != len(want) {
			t.Fatalf("%s: bundle paths = %v, want %v", target, paths, want)
		}
		for i := range want {
			if paths[i] != want[i] {
				t.Errorf("%s: bundle paths = %v, want %v", target, paths, want)
			}
		}
	}
}

func TestVocabulary_German(t *testing.T) {
	body, err := bundledskills.Vocabulary("de")
	if err != nil {
		t.Fatalf("Vocabulary: %v", err)
	}
	if !bytes.HasPrefix(body, []byte("# SDD Vokabular")) {
		t.Errorf("vocabulary must open with its heading, no frontmatter:\n%.80s", body)
	}
	if !bytes.Contains(body, []byte("Entscheidung")) {
		t.Errorf("German vocabulary missing expected terms:\n%s", body)
	}
}

func TestVocabulary_GermanLayersRenderFromTheModel(t *testing.T) {
	body, err := bundledskills.Vocabulary("de")
	if err != nil {
		t.Fatalf("Vocabulary: %v", err)
	}
	for _, m := range model.LayerMeanings() {
		for _, term := range []string{m.German.Name, m.German.Definition, m.German.Example} {
			if !bytes.Contains(body, []byte(term)) {
				t.Errorf("the German layer table should carry the model's %s terms, missing %q", m.Layer, term)
			}
		}
	}
}

func TestVocabulary_MissingLocale(t *testing.T) {
	if _, err := bundledskills.Vocabulary("fr"); err == nil {
		t.Fatal("expected an error for a locale the bundle does not ship")
	}
}

// TestLoadRendersProfiles checks that every render profile resolves all
// template actions, opens the engine flow, matches its host frontmatter, and
// produces identical output for targets sharing the agent-skills profile.
func TestLoadRendersProfiles(t *testing.T) {
	badMarkers := []string{"{{ inject", "{{inject", "{{ if", "{{if", "{{ template", "{{template", "{{ end", "{{ else"}
	renderedSkills := map[model.AgentTarget][]byte{}
	for _, target := range model.KnownAgentTargets {
		b, err := bundledskills.Load(target)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		var skill []byte
		for _, e := range b.Entries {
			for _, m := range badMarkers {
				if bytes.Contains(e.Content, []byte(m)) {
					t.Errorf("%s: %s/%s: unrendered template action %q survived render", target, e.Skill, e.RelPath, m)
				}
			}
			if e.RelPath == "SKILL.md" {
				skill = e.Content
			}
		}
		renderedSkills[target] = skill
		if !bytes.HasPrefix(skill, []byte("---\nname: sdd\n")) {
			t.Errorf("%s: SKILL.md must be named sdd:\n%.80s", target, skill)
		}
		if !bytes.Contains(skill, []byte("`start_session`")) {
			t.Errorf("%s: SKILL.md does not open the engine flow", target)
		}
		for _, stale := range []string{"sdd-engine", "sdd-catchup", "sdd-bootstrap", "deprecated", "Deprecated"} {
			if bytes.Contains(skill, []byte(stale)) {
				t.Errorf("%s: SKILL.md still names %q", target, stale)
			}
		}
		desc, err := model.DescribeAgent(target)
		if err != nil {
			t.Fatalf("DescribeAgent(%s): %v", target, err)
		}
		hasCompat := bytes.Contains(skill, []byte("compatibility: Designed for Agent Skills compatible coding agents"))
		if desc.RenderProfile == model.SkillProfileAgentSkills && !hasCompat {
			t.Errorf("%s: SKILL.md missing the compatibility field", target)
		}
		if desc.RenderProfile == model.SkillProfileClaude && hasCompat {
			t.Errorf("%s: SKILL.md must not carry a compatibility field", target)
		}
	}
	if !bytes.Equal(renderedSkills[model.AgentCodex], renderedSkills[model.AgentAntigravity]) {
		t.Error("codex and antigravity share .agents/skills/ and must render identical SKILL.md bytes")
	}
}

func TestLoadRendersAgentDefinitionsOnlyForHarnessesReadingThem(t *testing.T) {
	for _, target := range model.KnownAgentTargets {
		b, err := bundledskills.Load(target)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if model.HasAgentDefinitions(target) != (len(b.Agents) > 0) {
			t.Errorf("%s: the bundle should carry agent definitions exactly when the harness reads them, got %d", target, len(b.Agents))
		}
	}
}
