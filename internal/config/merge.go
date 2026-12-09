package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/Lowpower/pigo/internal/bom"
)

// projectOverlay is the JSON keys a trusted project settings.json may supply.
// defaultProjectTrust is global-only and is not read from project files.
type projectOverlay struct {
	DefaultProvider            string                 `json:"defaultProvider"`
	DefaultModel               string                 `json:"defaultModel"`
	Theme                      string                 `json:"theme"`
	Thinking                   string                 `json:"thinking"`
	DefaultThinkingLevel       string                 `json:"defaultThinkingLevel"`
	ThinkingDisplay            string                 `json:"thinkingDisplay"`
	ContextWindow              int                    `json:"contextWindow"`
	CompactionOn               *bool                  `json:"compactionEnabled"`
	ReserveTokens              int                    `json:"compactionReserveTokens"`
	KeepRecentTokens           int                    `json:"compactionKeepRecentTokens"`
	Compaction                 *CompactionSettings    `json:"compaction"`
	SteeringMode               string                 `json:"steeringMode"`
	FollowUpMode               string                 `json:"followUpMode"`
	Retry                      *RetrySettings         `json:"retry"`
	ThinkingBudgets            map[string]int         `json:"thinkingBudgets"`
	ModelThinkingLevels        map[string]string      `json:"modelThinkingLevels"`
	HTTPIdleTimeoutMs          *int                   `json:"httpIdleTimeoutMs"`
	ExternalEditor             string                 `json:"externalEditor"`
	DoubleEscapeAction         string                 `json:"doubleEscapeAction"`
	TreeFilterMode             string                 `json:"treeFilterMode"`
	BranchSummary              *BranchSummarySettings `json:"branchSummary"`
	Terminal                   *TerminalSettings      `json:"terminal"`
	Markdown                   *MarkdownSettings      `json:"markdown"`
	Images                     *ImageSettings         `json:"images"`
	TUIMode                    string                 `json:"tuiMode"`
	FullscreenExitOutput       string                 `json:"fullscreenExitOutput"`
	ShellPath                  string                 `json:"shellPath"`
	DefaultTools               *[]string              `json:"defaultTools"`
	Codemode                   *CodemodeSettings      `json:"codemode"`
	EnabledModels              []string               `json:"enabledModels"`
	SessionDir                 string                 `json:"sessionDir"`
	SessionShareDestination    string                 `json:"sessionShareDestination"`
	QuietStartup               any                    `json:"quietStartup"`
	HTTPProxy                  string                 `json:"httpProxy"`
	EnableSkillCommands        *bool                  `json:"enableSkillCommands"`
	HideThinkingBlock          *bool                  `json:"hideThinkingBlock"`
	ShowCacheMissNotices       *bool                  `json:"showCacheMissNotices"`
	ShellCommandPrefix         string                 `json:"shellCommandPrefix"`
	EditorPaddingX             *int                   `json:"editorPaddingX"`
	OutputPad                  *int                   `json:"outputPad"`
	AutocompleteMaxVisible     *int                   `json:"autocompleteMaxVisible"`
	ShowHardwareCursor         *bool                  `json:"showHardwareCursor"`
	WebsocketConnectTimeoutMs  *int                   `json:"websocketConnectTimeoutMs"`
	FullscreenScrollbar        any                    `json:"fullscreenScrollbar"`
	FullscreenCopyOnSelect     *bool                  `json:"fullscreenCopyOnSelect"`
	FullscreenWheelScrollLines any                    `json:"fullscreenWheelScrollLines"`
	EnableAnalytics            *bool                  `json:"enableAnalytics"`
	TrackingID                 string                 `json:"trackingId"`
	Transport                  string                 `json:"transport"`
	Warnings                   map[string]any         `json:"warnings"`
	Packages                   []PackageEntry         `json:"packages"`
	Extensions                 []string               `json:"extensions"`
	Skills                     []string               `json:"skills"`
	Prompts                    []string               `json:"prompts"`
	Themes                     []string               `json:"themes"`
	NpmCommand                 []string               `json:"npmCommand"`
	Container                  *ContainerSettings     `json:"container"`
}

// ApplyProject overlays cwd/.pigo/settings.json onto user when trusted.
// Missing or unreadable project files leave user unchanged.
// An invalid sessionShareDestination is an error and the overlay is not applied.
// A busy settings lock is returned. Legacy keys are applied in memory and
// are not written back here.
func ApplyProject(user Config, cwd string, trusted bool) (Config, error) {
	if !trusted || cwd == "" {
		return user, nil
	}
	b, err := readSettingsLocked(filepath.Join(ProjectDir(cwd), "settings.json"))
	if err != nil {
		if errors.Is(err, errSettingsBusy) {
			return user, err
		}
		return user, nil
	}
	if len(bytes.TrimSpace(b)) > 0 {
		migrated, mErr := migrateSettingsBytes(b)
		if mErr != nil {
			return user, nil
		}
		b = migrated
	}
	dest, present, destErr := sessionShareDestinationIn(b)
	if present && destErr != nil {
		return user, destErr
	}
	q, qPresent, qErr := quietStartupIn(b)
	if qPresent && qErr != nil {
		return user, qErr
	}
	var over projectOverlay
	if err := json.Unmarshal(bom.Strip(b), &over); err != nil {
		return user, nil
	}
	out := applyOverlay(user, over)
	if present {
		out.SessionShareDestination = dest
	}
	if qPresent {
		out.QuietStartupFlag = q
	}
	return out, nil
}

func applyOverlay(user Config, over projectOverlay) Config {
	out := user
	if over.DefaultProvider != "" {
		out.DefaultProvider = over.DefaultProvider
		out.Provider = over.DefaultProvider
	}
	if over.DefaultModel != "" {
		out.DefaultModel = over.DefaultModel
		out.Model = over.DefaultModel
	}
	if over.Theme != "" {
		out.Theme = over.Theme
	}
	if over.Thinking != "" {
		out.Thinking = over.Thinking
	}
	if over.DefaultThinkingLevel != "" {
		out.DefaultThinkingLevel = over.DefaultThinkingLevel
	}
	if over.ThinkingDisplay != "" {
		out.ThinkingDisplay = over.ThinkingDisplay
	}
	if n := explicitContextWindow(over.ContextWindow); n > 0 {
		out.ContextWindow = n
	}
	if over.CompactionOn != nil {
		out.CompactionOn = over.CompactionOn
	}
	if over.ReserveTokens > 0 {
		out.ReserveTokens = over.ReserveTokens
	}
	if over.KeepRecentTokens > 0 {
		out.KeepRecentTokens = over.KeepRecentTokens
	}
	if over.Compaction != nil {
		if over.Compaction.Enabled != nil {
			out.Compaction.Enabled = over.Compaction.Enabled
		}
		if over.Compaction.ReserveTokens > 0 {
			out.Compaction.ReserveTokens = over.Compaction.ReserveTokens
		}
		if over.Compaction.KeepRecentTokens > 0 {
			out.Compaction.KeepRecentTokens = over.Compaction.KeepRecentTokens
		}
		if over.Compaction.ModelOverrides != nil {
			out.Compaction.ModelOverrides = mergeCompactionOverrides(out.Compaction.ModelOverrides, over.Compaction.ModelOverrides)
		}
	}
	if over.SteeringMode != "" {
		out.SteeringMode = over.SteeringMode
	}
	if over.FollowUpMode != "" {
		out.FollowUpMode = over.FollowUpMode
	}
	if over.Retry != nil {
		if over.Retry.Enabled != nil {
			out.Retry.Enabled = over.Retry.Enabled
		}
		if over.Retry.MaxRetries != nil {
			out.Retry.MaxRetries = over.Retry.MaxRetries
		}
		if over.Retry.BaseDelayMs != nil {
			out.Retry.BaseDelayMs = over.Retry.BaseDelayMs
		}
		if over.Retry.MaxAgentDelayMs != nil {
			out.Retry.MaxAgentDelayMs = over.Retry.MaxAgentDelayMs
		}
		if over.Retry.Provider != nil {
			out.Retry.Provider = over.Retry.Provider
		}
	}
	if over.ThinkingBudgets != nil {
		out.ThinkingBudgets = over.ThinkingBudgets
	}
	if over.ModelThinkingLevels != nil {
		out.ModelThinkingLevels = over.ModelThinkingLevels
	}
	if over.HTTPIdleTimeoutMs != nil {
		out.HTTPIdleTimeoutMs = over.HTTPIdleTimeoutMs
	}
	if over.ExternalEditor != "" {
		out.ExternalEditor = over.ExternalEditor
	}
	if over.DoubleEscapeAction != "" {
		out.DoubleEscapeAction = over.DoubleEscapeAction
	}
	if over.TreeFilterMode != "" {
		out.TreeFilterMode = over.TreeFilterMode
	}
	if over.BranchSummary != nil {
		if over.BranchSummary.SkipPrompt != nil {
			out.BranchSummary.SkipPrompt = over.BranchSummary.SkipPrompt
		}
		if over.BranchSummary.ReserveTokens > 0 {
			out.BranchSummary.ReserveTokens = over.BranchSummary.ReserveTokens
		}
	}
	if over.Terminal != nil {
		if over.Terminal.ShowImages != nil {
			out.Terminal.ShowImages = over.Terminal.ShowImages
		}
		if over.Terminal.ImageWidthCells != nil {
			out.Terminal.ImageWidthCells = over.Terminal.ImageWidthCells
		}
		if over.Terminal.Hyperlinks != nil {
			out.Terminal.Hyperlinks = over.Terminal.Hyperlinks
		}
		if over.Terminal.Images != nil {
			out.Terminal.Images = over.Terminal.Images
		}
		if over.Terminal.ClearOnShrink != nil {
			out.Terminal.ClearOnShrink = over.Terminal.ClearOnShrink
		}
		if over.Terminal.ShowTerminalProgress != nil {
			out.Terminal.ShowTerminalProgress = over.Terminal.ShowTerminalProgress
		}
		if over.Terminal.TrueColor != nil {
			out.Terminal.TrueColor = over.Terminal.TrueColor
		}
	}
	if over.Markdown != nil {
		if over.Markdown.Mermaid != "" {
			out.Markdown.Mermaid = over.Markdown.Mermaid
		}
		if over.Markdown.CodeBlockIndent != "" {
			out.Markdown.CodeBlockIndent = over.Markdown.CodeBlockIndent
		}
	}
	if over.Images != nil {
		if over.Images.BlockImages != nil {
			out.Images.BlockImages = over.Images.BlockImages
		}
		if over.Images.AutoResize != nil {
			out.Images.AutoResize = over.Images.AutoResize
		}
	}
	if over.TUIMode != "" {
		out.TUIMode = over.TUIMode
	}
	if over.FullscreenExitOutput != "" {
		out.FullscreenExitOutput = over.FullscreenExitOutput
	}
	if over.ShellPath != "" {
		out.ShellPath = over.ShellPath
	}
	if over.DefaultTools != nil {
		out.DefaultTools = MergeDefaultTools(user.DefaultTools, over.DefaultTools)
	}
	if over.Codemode != nil {
		if over.Codemode.Mode != "" {
			out.Codemode.Mode = over.Codemode.Mode
		}
		if over.Codemode.InlineBudget != nil {
			n := *over.Codemode.InlineBudget
			out.Codemode.InlineBudget = &n
		}
	}
	if over.EnabledModels != nil {
		out.EnabledModels = append([]string(nil), over.EnabledModels...)
	}
	if over.SessionDir != "" {
		out.SessionDir = over.SessionDir
	}
	if over.SessionShareDestination != "" {
		out.SessionShareDestination = over.SessionShareDestination
	}
	if over.QuietStartup != nil {
		out.QuietStartupFlag = over.QuietStartup
	}
	if over.HTTPProxy != "" {
		out.HTTPProxy = over.HTTPProxy
	}
	if over.EnableSkillCommands != nil {
		out.EnableSkillCommands = over.EnableSkillCommands
	}
	if over.HideThinkingBlock != nil {
		out.HideThinkingBlock = over.HideThinkingBlock
	}
	if over.ShowCacheMissNotices != nil {
		out.ShowCacheMissNotices = over.ShowCacheMissNotices
	}
	if over.ShellCommandPrefix != "" {
		out.ShellCommandPrefix = over.ShellCommandPrefix
	}
	if over.EditorPaddingX != nil {
		out.EditorPaddingX = over.EditorPaddingX
	}
	if over.OutputPad != nil {
		out.OutputPad = over.OutputPad
	}
	if over.AutocompleteMaxVisible != nil {
		out.AutocompleteMaxVisible = over.AutocompleteMaxVisible
	}
	if over.ShowHardwareCursor != nil {
		out.ShowHardwareCursor = over.ShowHardwareCursor
	}
	if over.WebsocketConnectTimeoutMs != nil {
		out.WebsocketConnectTimeoutMs = over.WebsocketConnectTimeoutMs
	}
	if over.FullscreenScrollbar != nil {
		out.FullscreenScrollbar = over.FullscreenScrollbar
	}
	if over.FullscreenCopyOnSelect != nil {
		out.FullscreenCopyOnSelect = over.FullscreenCopyOnSelect
	}
	if over.FullscreenWheelScrollLines != nil {
		out.FullscreenWheelScrollLines = over.FullscreenWheelScrollLines
	}
	if over.EnableAnalytics != nil {
		out.EnableAnalytics = over.EnableAnalytics
	}
	if over.TrackingID != "" {
		out.TrackingID = over.TrackingID
	}
	if over.Transport != "" {
		out.Transport = over.Transport
	}
	if over.Warnings != nil {
		out.Warnings = mergeAnyMap(out.Warnings, over.Warnings)
	}
	if over.Packages != nil {
		out.Packages = over.Packages
	}
	if over.Extensions != nil {
		out.Extensions = over.Extensions
	}
	if over.Skills != nil {
		out.Skills = over.Skills
	}
	if over.Prompts != nil {
		out.Prompts = over.Prompts
	}
	if over.Themes != nil {
		out.Themes = over.Themes
	}
	if over.NpmCommand != nil {
		out.NpmCommand = over.NpmCommand
	}
	if over.Container != nil {
		if over.Container.Image != "" {
			out.Container.Image = over.Container.Image
		}
		if over.Container.Mounts != nil {
			out.Container.Mounts = append([]ContainerMount(nil), over.Container.Mounts...)
		}
		if over.Container.Env != nil {
			out.Container.Env = append([]string(nil), over.Container.Env...)
		}
		if over.Container.Network != nil {
			on := *over.Container.Network
			out.Container.Network = &on
		}
	}
	applyNestedCompaction(&out)
	if out.Thinking == "" && out.DefaultThinkingLevel != "" {
		out.Thinking = out.DefaultThinkingLevel
	}
	if out.Thinking == "" {
		out.Thinking = "medium"
	}
	return out
}

func mergeCompactionOverrides(base, over map[string]CompactionTokenOverride) map[string]CompactionTokenOverride {
	out := make(map[string]CompactionTokenOverride, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		cur := out[k]
		if v.ReserveTokens != nil {
			cur.ReserveTokens = v.ReserveTokens
		}
		if v.KeepRecentTokens != nil {
			cur.KeepRecentTokens = v.KeepRecentTokens
		}
		out[k] = cur
	}
	return out
}

// CopyUISettings copies /settings-menu fields from src onto dst (user file).
func CopyUISettings(dst *Config, src Config) {
	if dst == nil {
		return
	}
	dst.Theme = src.Theme
	dst.Thinking = src.Thinking
	dst.CompactionOn = src.CompactionOn
	dst.SteeringMode = src.SteeringMode
	dst.FollowUpMode = src.FollowUpMode
	dst.Markdown = src.Markdown
	dst.Terminal = src.Terminal
	dst.Images = src.Images
	dst.DefaultProjectTrust = src.DefaultProjectTrust
	dst.DoubleEscapeAction = src.DoubleEscapeAction
	dst.TreeFilterMode = src.TreeFilterMode
	dst.SessionShareDestination = src.SessionShareDestination
	dst.CollapseChangelog = src.CollapseChangelog
	dst.EnableInstallTelemetry = src.EnableInstallTelemetry
	dst.TUIMode = src.TUIMode
	dst.FullscreenExitOutput = src.FullscreenExitOutput
	dst.HideThinkingBlock = src.HideThinkingBlock
	dst.ShowCacheMissNotices = src.ShowCacheMissNotices
	dst.ShellCommandPrefix = src.ShellCommandPrefix
	dst.AutocompleteMaxVisible = src.AutocompleteMaxVisible
	dst.FullscreenScrollbar = src.FullscreenScrollbar
	dst.FullscreenWheelScrollLines = src.FullscreenWheelScrollLines
	dst.Warnings = src.Warnings
}

func mergeAnyMap(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}
