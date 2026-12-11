package model

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// DelegateAgentName is the name of the subagent definition sdd init installs
// per harness for delegates (20260829-122157-d-cpt-zpe): its tool allowlist
// grants the sdd MCP tools and read-only tools only. Served dispatch
// instructions name it so a harness launches it.
const DelegateAgentName = "sdd_delegate"

// agentDefinitionSubs maps each target that reads subagent definitions to its
// directory below the user's home or the repository root. A target missing
// here reads none.
var agentDefinitionSubs = map[AgentTarget][]string{
	AgentClaude: {".claude", "agents"},
	AgentCodex:  {".codex", "agents"},
}

// HasAgentDefinitions reports whether target reads subagent definitions.
// Antigravity reads none: nothing is rendered, installed or pruned for it.
func HasAgentDefinitions(target AgentTarget) bool {
	_, ok := agentDefinitionSubs[target]
	return ok
}

// AgentDefinitionDir returns the directory a harness reads subagent
// definitions from: .claude/agents for Claude Code, .codex/agents for Codex,
// under the user's home or the repository root. Callers check
// HasAgentDefinitions first.
func AgentDefinitionDir(target AgentTarget, scope Scope, repoRoot, userHome string) (string, error) {
	sub, ok := agentDefinitionSubs[target]
	if !ok {
		return "", fmt.Errorf("agent target %q reads no agent definitions", target)
	}
	base := repoRoot
	switch scope {
	case ScopeUser:
		if userHome == "" {
			return "", fmt.Errorf("user home is required for user scope")
		}
		base = userHome
	case ScopeProject:
		if repoRoot == "" {
			return "", fmt.Errorf("repo root is required for project scope")
		}
	default:
		return "", fmt.Errorf("unknown scope: %q", scope)
	}
	return filepath.Join(append([]string{base}, sub...)...), nil
}

// SkillInstallTargets returns the targets init installs for, in input order:
// every target with agent definitions, plus one target per skill directory
// none of those already covers. Agent definitions live in a directory per
// target, so deduplicating by skill directory alone would drop them for the
// target that loses a shared directory.
func SkillInstallTargets(targets []AgentTarget, scope Scope, repoRoot, userHome string) ([]AgentTarget, error) {
	covered := make(map[string]bool, len(targets))
	for _, t := range targets {
		if !HasAgentDefinitions(t) {
			continue
		}
		dir, err := SkillInstallDir(t, scope, repoRoot, userHome)
		if err != nil {
			return nil, err
		}
		covered[dir] = true
	}

	out := make([]AgentTarget, 0, len(targets))
	for _, t := range targets {
		if HasAgentDefinitions(t) {
			out = append(out, t)
			continue
		}
		dir, err := SkillInstallDir(t, scope, repoRoot, userHome)
		if err != nil {
			return nil, err
		}
		if covered[dir] {
			continue
		}
		covered[dir] = true
		out = append(out, t)
	}
	return out, nil
}

// DroppedInstallTargets splits the recorded targets effective no longer lists.
// skills holds one target per skill directory no effective target still
// uses, preferring one with agent definitions so its prune takes those too.
// definitions holds every other dropped target with agent definitions: its
// own directory goes while the skill directory it shares stays.
func DroppedInstallTargets(recorded, effective []AgentTarget, scope Scope, repoRoot, userHome string) (skills, definitions []AgentTarget, err error) {
	ordered := make([]AgentTarget, 0, len(recorded))
	for _, t := range recorded {
		if HasAgentDefinitions(t) {
			ordered = append(ordered, t)
		}
	}
	for _, t := range recorded {
		if !HasAgentDefinitions(t) {
			ordered = append(ordered, t)
		}
	}

	skills, err = DroppedSkillTargets(ordered, effective, scope, repoRoot, userHome)
	if err != nil {
		return nil, nil, err
	}
	for _, t := range recorded {
		if HasAgentDefinitions(t) && !slices.Contains(effective, t) && !slices.Contains(skills, t) {
			definitions = append(definitions, t)
		}
	}
	return skills, definitions, nil
}

// tomlStampPrefix opens the comment lines carrying the install stamps of a
// TOML file, which has no frontmatter to hold them.
const tomlStampPrefix = "# "

// isTOML reports whether a bundle or installed path names a TOML file.
func isTOML(path string) bool { return strings.HasSuffix(path, ".toml") }

// renderTOMLStamped prefixes content with the install stamps as comment lines.
func renderTOMLStamped(content []byte, version, contentHash string) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%s%s: %s\n%s%s: %s\n", tomlStampPrefix, SkillStampVersion, version, tomlStampPrefix, SkillStampHash, contentHash)
	buf.Write(content)
	return buf.Bytes()
}

// parseTOMLStamped reads the stamp comment lines off the top of a TOML file,
// returning the stamps and the content below them.
func parseTOMLStamped(data []byte) (version, hash string, content []byte) {
	content = data
	for _, key := range []string{SkillStampVersion, SkillStampHash} {
		line, rest, found := bytes.Cut(content, []byte("\n"))
		value, ok := strings.CutPrefix(string(line), tomlStampPrefix+key+": ")
		if !found || !ok {
			return version, hash, content
		}
		if key == SkillStampVersion {
			version = value
		} else {
			hash = value
		}
		content = rest
	}
	return version, hash, content
}
