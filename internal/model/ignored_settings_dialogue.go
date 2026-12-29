package model

// dialogue.mode is a person's own: the committed config may not set it.
func init() {
	ignoredSettingRules = append(ignoredSettingRules, func(layer BaseConfig, source ConfigValueSource) []IgnoredSetting {
		if reason := ignoredDialogueMode(layer.Dialogue.Mode, source == ConfigSourceProject); reason != "" {
			return []IgnoredSetting{{Key: "dialogue.mode", Reason: reason}}
		}
		return nil
	})
	committedStrips = append(committedStrips, func(cfg *PerRepoConfig) bool {
		if cfg.Dialogue.Mode == "" {
			return false
		}
		cfg.Dialogue.Mode = ""
		return true
	})
}
