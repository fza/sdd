package model

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// MCPRegTarget is one config file `sdd init` manages to register the SDD MCP
// server for an agent, paired with the merge that brings it up to date.
type MCPRegTarget struct {
	// Path is the absolute path of the config file.
	Path string
	// Merge takes the file's current bytes (nil/empty when absent) and
	// returns the bytes to write, whether anything changed, and any parse
	// error. It adds the sdd registration when absent and leaves an existing
	// sdd entry untouched — the user owns it once it exists.
	Merge func(existing []byte) (merged []byte, changed bool, err error)
	// Remove takes the file's current bytes and returns them without the sdd
	// registration, nil when nothing else remains, and whether anything
	// changed. It rejects the malformed files Merge rejects.
	Remove func(existing []byte) (rest []byte, changed bool, err error)
	// Base is the root the file lives under: the repository or the user's
	// home, which every project on the machine shares.
	Base MCPRegBase
}

// MCPRegistrationTargets resolves the project-scope MCP registration and tool
// pre-allowance files declared for target in agentDescriptors (d-tac-wfl,
// 20261210-161436-d-tac-a3m). Repo-scoped artifacts require repoRoot; home-
// scoped artifacts (such as Antigravity's CLI permission settings) require
// userHome.
func MCPRegistrationTargets(target AgentTarget, repoRoot, userHome string) ([]MCPRegTarget, error) {
	desc, err := DescribeAgent(target)
	if err != nil {
		return nil, err
	}
	out := make([]MCPRegTarget, 0, len(desc.MCPArtifacts))
	for _, a := range desc.MCPArtifacts {
		var base string
		switch a.Base {
		case MCPRegRepo:
			if repoRoot == "" {
				return nil, fmt.Errorf("repo root is required for MCP registration")
			}
			base = repoRoot
		case MCPRegHome:
			if userHome == "" {
				return nil, fmt.Errorf("user home is required for %s MCP registration", target)
			}
			base = userHome
		default:
			return nil, fmt.Errorf("unknown MCP registration base %q", a.Base)
		}
		out = append(out, MCPRegTarget{
			Path:   filepath.Join(append([]string{base}, a.Sub...)...),
			Merge:  a.Merge,
			Remove: a.Remove,
			Base:   a.Base,
		})
	}
	return out, nil
}

// RepoMCPRegistrationTargets is MCPRegistrationTargets for the files inside
// the repository only. A file under the user's home is shared by every project
// on the machine, so a change to one repository neither writes nor removes it.
func RepoMCPRegistrationTargets(target AgentTarget, repoRoot string) ([]MCPRegTarget, error) {
	desc, err := DescribeAgent(target)
	if err != nil {
		return nil, err
	}
	if repoRoot == "" {
		return nil, fmt.Errorf("repo root is required for MCP registration")
	}
	var out []MCPRegTarget
	for _, a := range desc.MCPArtifacts {
		if a.Base != MCPRegRepo {
			continue
		}
		out = append(out, MCPRegTarget{
			Path:   filepath.Join(append([]string{repoRoot}, a.Sub...)...),
			Merge:  a.Merge,
			Remove: a.Remove,
			Base:   a.Base,
		})
	}
	return out, nil
}

const (
	claudeMCPAllowRule      = "mcp__sdd__*"
	antigravityMCPAllowRule = "mcp(sdd_sdd/*)"
)

// MergeClaudeMCPJSON ensures the project .mcp.json declares the stdio `sdd
// serve` server with alwaysLoad set. An existing sdd server entry is left
// verbatim (the user may have customized it); other servers and unknown
// top-level keys round-trip. Keys re-order (Go marshals maps sorted) — a
// one-time cost of not carrying a comment-preserving JSON editor.
func MergeClaudeMCPJSON(existing []byte) ([]byte, bool, error) {
	root, err := unmarshalJSONObject(existing, ".mcp.json")
	if err != nil {
		return nil, false, err
	}
	servers := map[string]any{}
	if raw, ok := root["mcpServers"]; ok {
		servers, ok = raw.(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf(".mcp.json: mcpServers is not an object")
		}
	}
	if _, ok := servers["sdd"]; ok {
		return existing, false, nil
	}
	servers["sdd"] = map[string]any{
		"type":       "stdio",
		"command":    "sdd",
		"args":       []any{"serve"},
		"env":        map[string]any{},
		"alwaysLoad": true,
	}
	root["mcpServers"] = servers
	return marshalJSONFile(root)
}

// MergeClaudeSettingsAllow ensures .claude/settings.json pre-allows the SDD
// MCP tools via an mcp__sdd__* entry in permissions.allow.
func MergeClaudeSettingsAllow(existing []byte) ([]byte, bool, error) {
	return mergePermissionsAllow(existing, "settings.json", claudeMCPAllowRule)
}

// MergeAntigravitySettingsAllow ensures ~/.gemini/antigravity-cli/settings.json
// pre-allows all tools from the plugin-namespaced sdd_sdd MCP server via
// permissions.allow, preserving existing keys such as trustedWorkspaces.
func MergeAntigravitySettingsAllow(existing []byte) ([]byte, bool, error) {
	return mergePermissionsAllow(existing, "settings.json", antigravityMCPAllowRule)
}

func mergePermissionsAllow(existing []byte, filename, allowRule string) ([]byte, bool, error) {
	root, err := unmarshalJSONObject(existing, filename)
	if err != nil {
		return nil, false, err
	}
	perms := map[string]any{}
	if raw, ok := root["permissions"]; ok {
		perms, ok = raw.(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("%s: permissions is not an object", filename)
		}
	}
	var allow []any
	if raw, ok := perms["allow"]; ok {
		allow, ok = raw.([]any)
		if !ok {
			return nil, false, fmt.Errorf("%s: permissions.allow is not an array", filename)
		}
	}
	for _, v := range allow {
		if s, _ := v.(string); s == allowRule {
			return existing, false, nil
		}
	}
	allow = append(allow, allowRule)
	perms["allow"] = allow
	root["permissions"] = perms
	return marshalJSONFile(root)
}

// MergeAntigravityPluginJSON ensures .agents/plugins/sdd/plugin.json declares
// the sdd workspace plugin with a version so strict validation passes. An
// existing manifest that already sets name is left untouched.
func MergeAntigravityPluginJSON(existing []byte) ([]byte, bool, error) {
	root, err := unmarshalJSONObject(existing, "plugin.json")
	if err != nil {
		return nil, false, err
	}
	if _, ok := root["name"]; ok {
		return existing, false, nil
	}
	root["name"] = "sdd"
	if _, ok := root["version"]; !ok {
		root["version"] = "1.0.0"
	}
	return marshalJSONFile(root)
}

// MergeAntigravityMCPJSON ensures .agents/plugins/sdd/mcp_config.json declares
// the stdio `sdd serve` server. An existing sdd entry is left untouched.
func MergeAntigravityMCPJSON(existing []byte) ([]byte, bool, error) {
	root, err := unmarshalJSONObject(existing, "mcp_config.json")
	if err != nil {
		return nil, false, err
	}
	servers := map[string]any{}
	if raw, ok := root["mcpServers"]; ok {
		servers, ok = raw.(map[string]any)
		if !ok {
			return nil, false, fmt.Errorf("mcp_config.json: mcpServers is not an object")
		}
	}
	if _, ok := servers["sdd"]; ok {
		return existing, false, nil
	}
	servers["sdd"] = map[string]any{
		"command": "sdd",
		"args":    []any{"serve"},
	}
	root["mcpServers"] = servers
	return marshalJSONFile(root)
}

func unmarshalJSONObject(existing []byte, filename string) (map[string]any, error) {
	if len(bytes.TrimSpace(existing)) == 0 {
		return map[string]any{}, nil
	}
	var root map[string]any
	if err := json.Unmarshal(existing, &root); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", filename, err)
	}
	if root == nil {
		return nil, fmt.Errorf("%s: root must be a JSON object", filename)
	}
	return root, nil
}

// marshalJSONFile renders a config map as 2-space-indented JSON with a
// trailing newline — matching the repo's committed .mcp.json / settings.json
// style. Always reports changed=true; callers gate on it only after deciding
// a write is warranted.
func marshalJSONFile(root map[string]any) ([]byte, bool, error) {
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, false, fmt.Errorf("encoding config: %w", err)
	}
	return append(out, '\n'), true, nil
}

// codexSDDBlock is the [mcp_servers.sdd] table for Codex's config.toml. cwd
// pins the server to the project; default_tools_approval_mode = "approve"
// pre-allows its tools; env_vars forwards SSH_AUTH_SOCK so `sdd serve` under
// Codex's filtered environment can reach the ssh-agent and sign commits
// without hanging (d-tac-ay1).
const codexSDDHeader = "[mcp_servers.sdd]"
const codexSDDBlock = codexSDDHeader + "\n" +
	"command = \"sdd\"\n" +
	"args = [\"serve\"]\n" +
	"cwd = \".\"\n" +
	"default_tools_approval_mode = \"approve\"\n" +
	"env_vars = [\"SSH_AUTH_SOCK\"]\n"

// MergeCodexConfigTOML ensures Codex's config.toml carries the [mcp_servers.sdd]
// table. TOML has no stdlib parser, so this stays text-only: an existing
// [mcp_servers.sdd] header means the user owns the block and it is left
// verbatim (comments and all); otherwise the canonical block is appended,
// preserving everything already in the file.
func MergeCodexConfigTOML(existing []byte) ([]byte, bool, error) {
	if len(bytes.TrimSpace(existing)) == 0 {
		return []byte(codexSDDBlock), true, nil
	}
	sc := bufio.NewScanner(bytes.NewReader(existing))
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) == codexSDDHeader {
			return existing, false, nil
		}
	}
	if err := sc.Err(); err != nil {
		return nil, false, fmt.Errorf("scanning config.toml: %w", err)
	}
	out := make([]byte, 0, len(existing)+len(codexSDDBlock)+2)
	out = append(out, existing...)
	if existing[len(existing)-1] != '\n' {
		out = append(out, '\n')
	}
	out = append(out, '\n')
	out = append(out, codexSDDBlock...)
	return out, true, nil
}

// RemoveClaudeMCPJSON drops the sdd server from a project .mcp.json, and
// mcpServers with it when no other server remains.
func RemoveClaudeMCPJSON(existing []byte) ([]byte, bool, error) {
	if len(bytes.TrimSpace(existing)) == 0 {
		return existing, false, nil
	}
	root := map[string]any{}
	err := json.Unmarshal(existing, &root)
	if err != nil {
		return nil, false, fmt.Errorf("parsing .mcp.json: %w", err)
	}
	servers, ok := root["mcpServers"].(map[string]any)
	if !ok {
		return existing, false, nil
	}
	if _, ok := servers["sdd"]; !ok {
		return existing, false, nil
	}
	delete(servers, "sdd")
	if len(servers) == 0 {
		delete(root, "mcpServers")
	}
	return marshalRemainder(root)
}

// RemoveClaudeSettingsAllow drops the mcp__sdd__* rule from
// .claude/settings.json, and permissions.allow and permissions with it when
// they end up empty.
func RemoveClaudeSettingsAllow(existing []byte) ([]byte, bool, error) {
	if len(bytes.TrimSpace(existing)) == 0 {
		return existing, false, nil
	}
	root := map[string]any{}
	err := json.Unmarshal(existing, &root)
	if err != nil {
		return nil, false, fmt.Errorf("parsing settings.json: %w", err)
	}
	perms, ok := root["permissions"].(map[string]any)
	if !ok {
		return existing, false, nil
	}
	allow, _ := perms["allow"].([]any)
	kept := make([]any, 0, len(allow))
	for _, rule := range allow {
		if s, _ := rule.(string); s != claudeMCPAllowRule {
			kept = append(kept, rule)
		}
	}
	if len(kept) == len(allow) {
		return existing, false, nil
	}
	perms["allow"] = kept
	if len(kept) == 0 {
		delete(perms, "allow")
	}
	if len(perms) == 0 {
		delete(root, "permissions")
	}
	return marshalRemainder(root)
}

func marshalRemainder(root map[string]any) ([]byte, bool, error) {
	if len(root) == 0 {
		return nil, true, nil
	}
	return marshalJSONFile(root)
}

// RemoveCodexConfigTOML drops the [mcp_servers.sdd] table, up to the next
// table header, from Codex's config.toml.
func RemoveCodexConfigTOML(existing []byte) ([]byte, bool, error) {
	lines := strings.SplitAfter(string(existing), "\n")
	var kept []string
	inBlock, found := false, false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == codexSDDHeader {
			inBlock, found = true, true
			continue
		}
		if inBlock && strings.HasPrefix(trimmed, "[") {
			inBlock = false
		}
		if !inBlock {
			kept = append(kept, line)
		}
	}
	if !found {
		return existing, false, nil
	}
	rest := strings.TrimRight(strings.Join(kept, ""), "\n")
	if strings.TrimSpace(rest) == "" {
		return nil, true, nil
	}
	return []byte(rest + "\n"), true, nil
}

// RemoveAntigravityPluginJSON drops the sdd plugin's name and version from
// .agents/plugins/sdd/plugin.json, and the file with them when nothing else
// remains. A manifest naming another plugin is left untouched.
func RemoveAntigravityPluginJSON(existing []byte) ([]byte, bool, error) {
	root, err := unmarshalJSONObject(existing, "plugin.json")
	if err != nil {
		return nil, false, err
	}
	if name, _ := root["name"].(string); name != "sdd" {
		return existing, false, nil
	}
	delete(root, "name")
	delete(root, "version")
	return marshalRemainder(root)
}

// RemoveAntigravityMCPJSON drops the sdd server from
// .agents/plugins/sdd/mcp_config.json, and mcpServers with it when no other
// server remains.
func RemoveAntigravityMCPJSON(existing []byte) ([]byte, bool, error) {
	root, err := unmarshalJSONObject(existing, "mcp_config.json")
	if err != nil {
		return nil, false, err
	}
	raw, ok := root["mcpServers"]
	if !ok {
		return existing, false, nil
	}
	servers, ok := raw.(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("mcp_config.json: mcpServers is not an object")
	}
	if _, ok := servers["sdd"]; !ok {
		return existing, false, nil
	}
	delete(servers, "sdd")
	if len(servers) == 0 {
		delete(root, "mcpServers")
	}
	return marshalRemainder(root)
}

// RemoveAntigravitySettingsAllow drops the sdd_sdd allow rule from
// ~/.gemini/antigravity-cli/settings.json, and permissions.allow and
// permissions with it when they end up empty; other keys such as
// trustedWorkspaces stay.
func RemoveAntigravitySettingsAllow(existing []byte) ([]byte, bool, error) {
	root, err := unmarshalJSONObject(existing, "settings.json")
	if err != nil {
		return nil, false, err
	}
	rawPerms, ok := root["permissions"]
	if !ok {
		return existing, false, nil
	}
	perms, ok := rawPerms.(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("settings.json: permissions is not an object")
	}
	var allow []any
	if raw, ok := perms["allow"]; ok {
		allow, ok = raw.([]any)
		if !ok {
			return nil, false, fmt.Errorf("settings.json: permissions.allow is not an array")
		}
	}
	kept := make([]any, 0, len(allow))
	for _, rule := range allow {
		if s, _ := rule.(string); s != antigravityMCPAllowRule {
			kept = append(kept, rule)
		}
	}
	if len(kept) == len(allow) {
		return existing, false, nil
	}
	perms["allow"] = kept
	if len(kept) == 0 {
		delete(perms, "allow")
	}
	if len(perms) == 0 {
		delete(root, "permissions")
	}
	return marshalRemainder(root)
}
