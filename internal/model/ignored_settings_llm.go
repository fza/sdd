package model

// Transcripts hold graph content, so llm.debug is a person's own.
func init() {
	ignoredSettingRules = append(ignoredSettingRules, func(layer BaseConfig, source ConfigValueSource) []IgnoredSetting {
		if source != ConfigSourceProject || layer.LLM.Debug == nil {
			return nil
		}
		return []IgnoredSetting{{Key: "llm.debug", Reason: personalOnly.reason()}}
	})
	committedStrips = append(committedStrips, func(cfg *PerRepoConfig) bool {
		if cfg.LLM.Debug == nil {
			return false
		}
		cfg.LLM.Debug = nil
		return true
	})
}
