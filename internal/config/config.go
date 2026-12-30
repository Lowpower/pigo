package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/Lowpower/pigo/internal/bom"
	"github.com/Lowpower/pigo/internal/models"
)

// DefaultContextWindow is the effective window when the user did not set
// contextWindow and the selected model has no catalog value.
const DefaultContextWindow = 200000

// explicitContextWindow drops non-positive values and the historical
// auto-persisted default. 200000 was written by Save for every install and
// is not a user choice; any other positive value is an override.
func explicitContextWindow(n int) int {
	if n <= 0 || n == DefaultContextWindow {
		return 0
	}
	return n
}

// Config holds the resolved pigo settings. Keys are defaultProvider /
// defaultModel / theme, with aliases (provider / model) for the earlier scaffold.
type Config struct {
	Provider                   string                `mapstructure:"provider"`
	Model                      string                `mapstructure:"model"`
	DefaultProvider            string                `mapstructure:"defaultProvider"`
	DefaultModel               string                `mapstructure:"defaultModel"`
	Theme                      string                `mapstructure:"theme"`
	Thinking                   string                `mapstructure:"thinking"`
	DefaultThinkingLevel       string                `mapstructure:"defaultThinkingLevel"`
	ThinkingDisplay            string                `mapstructure:"thinkingDisplay"`
	ContextWindow              int                   `mapstructure:"contextWindow"`
	CompactionOn               *bool                 `mapstructure:"compactionEnabled"`
	ReserveTokens              int                   `mapstructure:"compactionReserveTokens"`
	KeepRecentTokens           int                   `mapstructure:"compactionKeepRecentTokens"`
	Compaction                 CompactionSettings    `mapstructure:"compaction"`
	SteeringMode               string                `mapstructure:"steeringMode"`
	FollowUpMode               string                `mapstructure:"followUpMode"`
	Retry                      RetrySettings         `mapstructure:"retry"`
	ThinkingBudgets            map[string]int        `mapstructure:"thinkingBudgets"`
	ModelThinkingLevels        map[string]string     `mapstructure:"modelThinkingLevels"`
	HTTPIdleTimeoutMs          *int                  `mapstructure:"httpIdleTimeoutMs"`
	ExternalEditor             string                `mapstructure:"externalEditor"`
	DoubleEscapeAction         string                `mapstructure:"doubleEscapeAction"`
	TreeFilterMode             string                `mapstructure:"treeFilterMode"`
	BranchSummary              BranchSummarySettings `mapstructure:"branchSummary"`
	Terminal                   TerminalSettings      `mapstructure:"terminal"`
	Markdown                   MarkdownSettings      `mapstructure:"markdown"`
	Images                     ImageSettings         `mapstructure:"images"`
	TUIMode                    string                `mapstructure:"tuiMode"`
	FullscreenExitOutput       string                `mapstructure:"fullscreenExitOutput"`
	LastChangelogVersion       string                `mapstructure:"lastChangelogVersion"`
	CollapseChangelog          *bool                 `mapstructure:"collapseChangelog"`
	EnableInstallTelemetry     *bool                 `mapstructure:"enableInstallTelemetry"`
	ShellPath                  string                `mapstructure:"shellPath"`
	DefaultTools               *[]string             `mapstructure:"defaultTools"`
	Codemode                   CodemodeSettings      `mapstructure:"codemode"`
	EnabledModels              []string              `mapstructure:"enabledModels"`
	DefaultProjectTrust        string                `mapstructure:"defaultProjectTrust"`
	SessionDir                 string                `mapstructure:"sessionDir"`
	SessionShareDestination    string                `mapstructure:"sessionShareDestination"`
	QuietStartupFlag           any                   `mapstructure:"quietStartup"`
	HTTPProxy                  string                `mapstructure:"httpProxy"`
	EnableSkillCommands        *bool                 `mapstructure:"enableSkillCommands"`
	HideThinkingBlock          *bool                 `mapstructure:"hideThinkingBlock"`
	ShowCacheMissNotices       *bool                 `mapstructure:"showCacheMissNotices"`
	CacheWarming               string                `mapstructure:"cacheWarming"`
	ShellCommandPrefix         string                `mapstructure:"shellCommandPrefix"`
	EditorPaddingX             *int                  `mapstructure:"editorPaddingX"`
	OutputPad                  *int                  `mapstructure:"outputPad"`
	AutocompleteMaxVisible     *int                  `mapstructure:"autocompleteMaxVisible"`
	ShowHardwareCursor         *bool                 `mapstructure:"showHardwareCursor"`
	WebsocketConnectTimeoutMs  *int                  `mapstructure:"websocketConnectTimeoutMs"`
	FullscreenScrollbar        any                   `mapstructure:"fullscreenScrollbar"`
	FullscreenCopyOnSelect     *bool                 `mapstructure:"fullscreenCopyOnSelect"`
	FullscreenWheelScrollLines any                   `mapstructure:"fullscreenWheelScrollLines"`
	EnableAnalytics            *bool                 `mapstructure:"enableAnalytics"`
	TrackingID                 string                `mapstructure:"trackingId"`
	DeviceID                   string                `mapstructure:"deviceId"`
	Transport                  string                `mapstructure:"transport"`
	Warnings                   map[string]any        `mapstructure:"warnings"`

	Packages          []PackageEntry `mapstructure:"-" json:"packages,omitempty"`
	Extensions        []string       `mapstructure:"-" json:"extensions,omitempty"`
	Skills            []string       `mapstructure:"-" json:"skills,omitempty"`
	Prompts           []string       `mapstructure:"-" json:"prompts,omitempty"`
	Themes            []string       `mapstructure:"-" json:"themes,omitempty"`
	NpmCommand        []string       `mapstructure:"-" json:"npmCommand,omitempty"`
	SelfUpdateCommand []string       `mapstructure:"-" json:"selfUpdateCommand,omitempty"`

	Container ContainerSettings `mapstructure:"container"`
}

// CodemodeSettings is settings.codemode.
type CodemodeSettings struct {
	Mode         string `mapstructure:"mode" json:"mode,omitempty"`
	InlineBudget *int   `mapstructure:"inlineBudget" json:"inlineBudget,omitempty"`
}

// CodemodeMode is "on" or "only". Any other value is "on".
func (c Config) CodemodeMode() string {
	if strings.EqualFold(strings.TrimSpace(c.Codemode.Mode), "only") {
		return "only"
	}
	return "on"
}

// CodemodeInlineBudget is the declaration budget for the codemode tool
// description. Unset or negative means 3000. Zero lists namespaces only.
func (c Config) CodemodeInlineBudget() int {
	if c.Codemode.InlineBudget == nil || *c.Codemode.InlineBudget < 0 {
		return 3000
	}
	return *c.Codemode.InlineBudget
}

// ContainerSettings is settings.container (opt-in Docker tool isolation).
type ContainerSettings struct {
	Image   string           `mapstructure:"image" json:"image,omitempty"`
	Mounts  []ContainerMount `mapstructure:"mounts" json:"mounts,omitempty"`
	Env     []string         `mapstructure:"env" json:"env,omitempty"`
	Network *bool            `mapstructure:"network" json:"network,omitempty"`
}

// ContainerMount is one extra host→container bind.
type ContainerMount struct {
	Host      string `mapstructure:"host" json:"host"`
	Container string `mapstructure:"container" json:"container"`
}

// CompactionSettings is settings.compaction.
type CompactionSettings struct {
	Enabled          *bool                              `mapstructure:"enabled" json:"enabled,omitempty"`
	ReserveTokens    int                                `mapstructure:"reserveTokens" json:"reserveTokens,omitempty"`
	KeepRecentTokens int                                `mapstructure:"keepRecentTokens" json:"keepRecentTokens,omitempty"`
	ModelOverrides   map[string]CompactionTokenOverride `mapstructure:"modelOverrides" json:"modelOverrides,omitempty"`
}

// CompactionTokenOverride is one compaction.modelOverrides entry.
type CompactionTokenOverride struct {
	ReserveTokens    *int `mapstructure:"reserveTokens" json:"reserveTokens,omitempty"`
	KeepRecentTokens *int `mapstructure:"keepRecentTokens" json:"keepRecentTokens,omitempty"`
}

// RetrySettings is settings.retry (enabled default true, maxRetries 3, baseDelayMs 2000).
type RetrySettings struct {
	Enabled         *bool                  `mapstructure:"enabled" json:"enabled,omitempty"`
	MaxRetries      *int                   `mapstructure:"maxRetries" json:"maxRetries,omitempty"`
	BaseDelayMs     *int                   `mapstructure:"baseDelayMs" json:"baseDelayMs,omitempty"`
	MaxAgentDelayMs *int                   `mapstructure:"maxAgentDelayMs" json:"maxAgentDelayMs,omitempty"`
	Provider        *ProviderRetrySettings `mapstructure:"provider" json:"provider,omitempty"`
}

// ProviderRetrySettings is settings.retry.provider.
type ProviderRetrySettings struct {
	TimeoutMs       *int `mapstructure:"timeoutMs" json:"timeoutMs,omitempty"`
	MaxRetries      *int `mapstructure:"maxRetries" json:"maxRetries,omitempty"`
	MaxRetryDelayMs *int `mapstructure:"maxRetryDelayMs" json:"maxRetryDelayMs,omitempty"`
}

// BranchSummarySettings is settings.branchSummary.
type BranchSummarySettings struct {
	SkipPrompt    *bool `mapstructure:"skipPrompt" json:"skipPrompt,omitempty"`
	ReserveTokens int   `mapstructure:"reserveTokens" json:"reserveTokens,omitempty"`
}

// TerminalSettings is settings.terminal.
type TerminalSettings struct {
	ShowImages           *bool `mapstructure:"showImages" json:"showImages,omitempty"`
	ImageWidthCells      *int  `mapstructure:"imageWidthCells" json:"imageWidthCells,omitempty"`
	Hyperlinks           any   `mapstructure:"hyperlinks" json:"hyperlinks,omitempty"`
	Images               any   `mapstructure:"images" json:"images,omitempty"`
	ClearOnShrink        *bool `mapstructure:"clearOnShrink" json:"clearOnShrink,omitempty"`
	ShowTerminalProgress *bool `mapstructure:"showTerminalProgress" json:"showTerminalProgress,omitempty"`
	TrueColor            any   `mapstructure:"trueColor" json:"trueColor,omitempty"`
}

// ImageSettings is settings.images.
type ImageSettings struct {
	BlockImages *bool `mapstructure:"blockImages" json:"blockImages,omitempty"`
	AutoResize  *bool `mapstructure:"autoResize" json:"autoResize,omitempty"`
}

// MarkdownSettings is settings.markdown.
type MarkdownSettings struct {
	Mermaid         string `mapstructure:"mermaid" json:"mermaid,omitempty"`
	CodeBlockIndent string `mapstructure:"codeBlockIndent" json:"codeBlockIndent,omitempty"`
}

// ResourceKinds is the settings.json key order for discovered resources.
var ResourceKinds = []string{"extensions", "skills", "prompts", "themes"}

// ResourcePaths returns the top-level path/override list for a resource kind.
func (c *Config) ResourcePaths(kind string) []string {
	switch kind {
	case "extensions":
		return c.Extensions
	case "skills":
		return c.Skills
	case "prompts":
		return c.Prompts
	case "themes":
		return c.Themes
	default:
		return nil
	}
}

// SetResourcePaths writes the top-level path/override list for a resource kind.
func (c *Config) SetResourcePaths(kind string, paths []string) {
	switch kind {
	case "extensions":
		c.Extensions = paths
	case "skills":
		c.Skills = paths
	case "prompts":
		c.Prompts = paths
	case "themes":
		c.Themes = paths
	}
}

// CompactionEnabled reports whether auto-compaction is on (default true).
func (c Config) CompactionEnabled() bool {
	if c.CompactionOn == nil {
		return true
	}
	return *c.CompactionOn
}

func applyNestedCompaction(cfg *Config) {
	if cfg.Compaction.Enabled != nil {
		cfg.CompactionOn = cfg.Compaction.Enabled
	}
	if cfg.Compaction.ReserveTokens > 0 {
		cfg.ReserveTokens = cfg.Compaction.ReserveTokens
	}
	if cfg.Compaction.KeepRecentTokens > 0 {
		cfg.KeepRecentTokens = cfg.Compaction.KeepRecentTokens
	}
}

// QuietStartup reports whether startup output is fully suppressed.
// Unset and false keep the full listing. Only boolean true hides it.
func (c Config) QuietStartup() bool {
	mode, ok := c.quietStartupMode()
	return ok && mode == "true"
}

// ShowStartupHeader reports whether the version and key-hint header is shown.
// Hidden only when quietStartup is true.
func (c Config) ShowStartupHeader() bool {
	return !c.QuietStartup()
}

// ShowStartupDetails reports whether the model scope and loaded-resource
// listing are shown. Hidden for true and "header".
func (c Config) ShowStartupDetails() bool {
	mode, ok := c.quietStartupMode()
	if !ok {
		return true
	}
	return mode == "false"
}

// quietStartupMode is "false", "true", or "header". ok is false when unset.
func (c Config) quietStartupMode() (string, bool) {
	switch v := c.QuietStartupFlag.(type) {
	case bool:
		if v {
			return "true", true
		}
		return "false", true
	case string:
		if v == "header" {
			return "header", true
		}
	}
	return "", false
}

// SkillCommandsEnabled reports whether skills register as /skill:name (default true).
func (c Config) SkillCommandsEnabled() bool {
	if c.EnableSkillCommands == nil {
		return true
	}
	return *c.EnableSkillCommands
}

// CollapsedChangelog reports whether startup changelog is condensed (default false).
func (c Config) CollapsedChangelog() bool {
	return c.CollapseChangelog != nil && *c.CollapseChangelog
}

// InstallTelemetryEnabled reports whether changelog-detected updates send install telemetry (default true).
func (c Config) InstallTelemetryEnabled() bool {
	if c.EnableInstallTelemetry == nil {
		return true
	}
	return *c.EnableInstallTelemetry
}

// RetryEnabled reports whether auto-retry is on (default true).
func (c Config) RetryEnabled() bool {
	if c.Retry.Enabled == nil {
		return true
	}
	return *c.Retry.Enabled
}

// RetryMaxRetries is the retry budget (default 3). 0 means no retries.
func (c Config) RetryMaxRetries() int {
	if c.Retry.MaxRetries == nil {
		return 3
	}
	return *c.Retry.MaxRetries
}

// RetryBaseDelayMs is the exponential backoff base (default 2000).
func (c Config) RetryBaseDelayMs() int {
	if c.Retry.BaseDelayMs == nil {
		return 2000
	}
	return *c.Retry.BaseDelayMs
}

// RetryMaxAgentDelayMs caps agent-level retry backoff (default 60000).
func (c Config) RetryMaxAgentDelayMs() int {
	if c.Retry.MaxAgentDelayMs == nil {
		return 60000
	}
	if *c.Retry.MaxAgentDelayMs < 0 {
		return 0
	}
	return *c.Retry.MaxAgentDelayMs
}

// CapRetryDelayMs applies retry.maxAgentDelayMs to an exponential backoff delay.
func (c Config) CapRetryDelayMs(delayMs int) int {
	limit := c.RetryMaxAgentDelayMs()
	if limit > 0 && delayMs > limit {
		return limit
	}
	return delayMs
}

// CompactionReserveTokens is the per-model or ordinary reserve budget (default 16384).
func (c Config) CompactionReserveTokens(provider, model string) int {
	if o, ok := c.compactionOverride(provider, model); ok && o.ReserveTokens != nil {
		return *o.ReserveTokens
	}
	if c.ReserveTokens > 0 {
		return c.ReserveTokens
	}
	return 16384
}

// CompactionKeepRecentTokens is the per-model or ordinary keep-recent budget (default 20000).
func (c Config) CompactionKeepRecentTokens(provider, model string) int {
	if o, ok := c.compactionOverride(provider, model); ok && o.KeepRecentTokens != nil {
		return *o.KeepRecentTokens
	}
	if c.KeepRecentTokens > 0 {
		return c.KeepRecentTokens
	}
	return 20000
}

func (c Config) compactionOverride(provider, model string) (CompactionTokenOverride, bool) {
	if len(c.Compaction.ModelOverrides) == 0 {
		return CompactionTokenOverride{}, false
	}
	key := strings.TrimSpace(provider) + "/" + strings.TrimSpace(model)
	o, ok := c.Compaction.ModelOverrides[key]
	return o, ok
}

// AnthropicExtraUsageWarning reports whether to warn about Anthropic subscription extra usage (default true).
func (c Config) AnthropicExtraUsageWarning() bool {
	if c.Warnings == nil {
		return true
	}
	v, ok := c.Warnings["anthropicExtraUsage"]
	if !ok || v == nil {
		return true
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s != "false" && s != "0" && s != "off" && s != "no"
	default:
		return true
	}
}

// SetAnthropicExtraUsageWarning writes warnings.anthropicExtraUsage.
func (c *Config) SetAnthropicExtraUsageWarning(on bool) {
	if c == nil {
		return
	}
	next := make(map[string]any, len(c.Warnings)+1)
	for k, v := range c.Warnings {
		next[k] = v
	}
	next["anthropicExtraUsage"] = on
	c.Warnings = next
}

// HTTPIdleTimeout is how long a provider response may go without bytes (default 5m). 0 disables it.
func (c Config) HTTPIdleTimeout() time.Duration {
	if c.HTTPIdleTimeoutMs == nil {
		return 5 * time.Minute
	}
	if *c.HTTPIdleTimeoutMs <= 0 {
		return 0
	}
	return time.Duration(*c.HTTPIdleTimeoutMs) * time.Millisecond
}

// DoubleEscape is tree, fork, or none (default tree).
func (c Config) DoubleEscape() string {
	switch c.DoubleEscapeAction {
	case "fork", "none", "tree":
		return c.DoubleEscapeAction
	default:
		return "tree"
	}
}

// ContainerImage is settings.container.image (empty means host tools).
func (c Config) ContainerImage() string {
	return strings.TrimSpace(c.Container.Image)
}

// ContainerNetwork reports whether the tool container may use the host network.
// Default is false: docker run --network=none.
func (c Config) ContainerNetwork() bool {
	return c.Container.Network != nil && *c.Container.Network
}

// DefaultBuiltinTools is the initial built-in selection when defaultTools is unset.
func DefaultBuiltinTools() []string {
	return []string{"read", "bash", "edit", "write"}
}

// InitialBuiltinTools resolves settings.defaultTools into the built-in names
// enabled at startup. Unset settings resolve to read, bash, edit, write.
// An empty list resolves to no names. +name and -name adjust that base.
// The raw entries stay on DefaultTools.
func (c Config) InitialBuiltinTools() []string {
	if c.DefaultTools == nil {
		return DefaultBuiltinTools()
	}
	return ResolveDefaultTools(*c.DefaultTools)
}

// ShowImages reports whether the TUI should inline tool-result images (default true).
func (c Config) ShowImages() bool {
	if c.Terminal.ShowImages == nil {
		return true
	}
	return *c.Terminal.ShowImages
}

// BlockImages reports whether images should be omitted from LLM requests (default false).
func (c Config) BlockImages() bool {
	return c.Images.BlockImages != nil && *c.Images.BlockImages
}

// ProjectTrustDefault is ask, always, or never (default ask).
func (c Config) ProjectTrustDefault() string {
	switch strings.ToLower(strings.TrimSpace(c.DefaultProjectTrust)) {
	case "always", "never", "ask":
		return strings.ToLower(strings.TrimSpace(c.DefaultProjectTrust))
	default:
		return "ask"
	}
}

// MermaidMode is off, final, or streaming (default streaming).
func (c Config) MermaidMode() string {
	switch strings.ToLower(strings.TrimSpace(c.Markdown.Mermaid)) {
	case "off", "final", "streaming":
		return strings.ToLower(strings.TrimSpace(c.Markdown.Mermaid))
	default:
		return "streaming"
	}
}

// TuiMode is regular or fullscreen (default fullscreen).
func (c Config) TuiMode() string {
	if strings.EqualFold(strings.TrimSpace(c.TUIMode), "regular") {
		return "regular"
	}
	return "fullscreen"
}

// FullscreenExit is transcript or resume-hint (default transcript).
func (c Config) FullscreenExit() string {
	if strings.EqualFold(strings.TrimSpace(c.FullscreenExitOutput), "resume-hint") {
		return "resume-hint"
	}
	return "transcript"
}

// TreeFilter is the initial /tree filter (default "default").
func (c Config) TreeFilter() string {
	switch c.TreeFilterMode {
	case "no-tools", "user-only", "labeled-only", "all", "default":
		return c.TreeFilterMode
	default:
		return "default"
	}
}

// BranchSummarySkipPrompt reports whether to skip the summarize dialog.
func (c Config) BranchSummarySkipPrompt() bool {
	if c.BranchSummary.SkipPrompt == nil {
		return false
	}
	return *c.BranchSummary.SkipPrompt
}

// BranchSummaryReserveTokens is the summarization token reserve (default 16384).
func (c Config) BranchSummaryReserveTokens() int {
	if c.BranchSummary.ReserveTokens > 0 {
		return c.BranchSummary.ReserveTokens
	}
	if c.ReserveTokens > 0 {
		return c.ReserveTokens
	}
	return 16384
}

// ModelThinkingLevel is the per-model default thinking override.
func (c Config) ModelThinkingLevel(provider, id string) string {
	if len(c.ModelThinkingLevels) == 0 || provider == "" || id == "" {
		return ""
	}
	return c.ModelThinkingLevels[provider+"/"+id]
}

// ResolvedProvider is the session provider, falling back to the saved default.
func (c Config) ResolvedProvider() string {
	if c.Provider != "" {
		return c.Provider
	}
	return c.DefaultProvider
}

// ResolvedModel is the session model, falling back to the saved default.
func (c Config) ResolvedModel() string {
	if c.Model != "" {
		return c.Model
	}
	return c.DefaultModel
}

// ExternalEditorCommand is settings.externalEditor, then $VISUAL, $EDITOR, then nano/notepad.
func (c Config) ExternalEditorCommand() string {
	if s := strings.TrimSpace(c.ExternalEditor); s != "" {
		return s
	}
	if v := os.Getenv("VISUAL"); v != "" {
		return v
	}
	if v := os.Getenv("EDITOR"); v != "" {
		return v
	}
	if runtime.GOOS == "windows" {
		return "notepad"
	}
	return "nano"
}

// DefaultConfigDir is ~/.pigo/agent (override with PIGO_CODING_AGENT_DIR).
func DefaultConfigDir() string {
	if d := os.Getenv("PIGO_CODING_AGENT_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".pigo", "agent")
	}
	return filepath.Join(home, ".pigo", "agent")
}

// Load reads settings.json from configDir. A missing file is not an error.
// Legacy keys are applied in memory. The file is rewritten on the next Save.
func Load(configDir string) (Config, error) {
	v := viper.New()
	v.SetConfigName("settings")
	v.SetConfigType("json")
	v.AddConfigPath(configDir)

	v.SetDefault("provider", "anthropic")
	v.SetDefault("model", models.DefaultID("anthropic"))
	v.SetDefault("theme", "system")
	v.SetDefault("thinking", "medium")
	v.SetDefault("contextWindow", 0)
	v.SetDefault("compactionReserveTokens", 16384)
	v.SetDefault("compactionKeepRecentTokens", 20000)
	v.SetDefault("steeringMode", "one-at-a-time")
	v.SetDefault("followUpMode", "one-at-a-time")
	v.SetDefault("doubleEscapeAction", "tree")
	v.SetDefault("treeFilterMode", "default")

	v.SetEnvPrefix("PIGO")
	v.AutomaticEnv()

	var cfg Config
	var file []byte
	settingsPath := filepath.Join(configDir, "settings.json")
	b, err := readSettingsLocked(settingsPath)
	if err != nil && !os.IsNotExist(err) {
		return cfg, err
	}
	if err == nil {
		file = b
		if len(bytes.TrimSpace(bom.Strip(b))) > 0 {
			migrated, mErr := migrateSettingsBytes(b)
			if mErr != nil {
				return cfg, mErr
			}
			file = migrated
		}
		if err := v.MergeConfig(bytes.NewReader(bom.Strip(file))); err != nil {
			return cfg, err
		}
	}
	if err := v.Unmarshal(&cfg); err != nil {
		return cfg, err
	}
	if len(file) > 0 {
		dest, present, err := sessionShareDestinationIn(file)
		if present && err != nil {
			return cfg, err
		}
		if present {
			cfg.SessionShareDestination = dest
		}
		q, qPresent, qErr := quietStartupIn(file)
		if qPresent && qErr != nil {
			return cfg, qErr
		}
		if qPresent {
			cfg.QuietStartupFlag = q
		}
	}
	if cfg.SessionShareDestination != "" && !validSessionShareDestination(cfg.SessionShareDestination) {
		return cfg, invalidSessionShareDestination(cfg.SessionShareDestination)
	}
	if cfg.Theme == "" {
		cfg.Theme = "system"
	}
	cfg.ContextWindow = explicitContextWindow(cfg.ContextWindow)
	if cfg.Thinking == "" && cfg.DefaultThinkingLevel != "" {
		cfg.Thinking = cfg.DefaultThinkingLevel
	}
	applyThinkingAlias(file, &cfg)
	applyThinkingDefault(&cfg)
	applyNestedCompaction(&cfg)
	fillPackages(file, &cfg)
	// Session current starts at the saved default (settings.json uses default*).
	if cfg.DefaultProvider != "" {
		cfg.Provider = cfg.DefaultProvider
	}
	if cfg.DefaultModel != "" {
		cfg.Model = cfg.DefaultModel
	}
	return cfg, nil
}

func applyThinkingAlias(file []byte, cfg *Config) {
	if cfg.DefaultThinkingLevel == "" || len(file) == 0 {
		return
	}
	var raw map[string]any
	if json.Unmarshal(bom.Strip(file), &raw) != nil {
		return
	}
	if _, ok := raw["thinking"]; ok {
		return
	}
	cfg.Thinking = cfg.DefaultThinkingLevel
}

func applyThinkingDefault(cfg *Config) {
	if cfg.Thinking == "" {
		cfg.Thinking = "medium"
	}
}

// ShareDestination is the /share target. An unset value is auto.
func (c Config) ShareDestination() string {
	if validSessionShareDestination(c.SessionShareDestination) {
		return c.SessionShareDestination
	}
	return "auto"
}

func validSessionShareDestination(s string) bool {
	switch s {
	case "auto", "gist", "radius":
		return true
	default:
		return false
	}
}

func invalidSessionShareDestination(s string) error {
	if s == "" {
		return errors.New(`invalid sessionShareDestination: expected "auto", "gist", or "radius"`)
	}
	return fmt.Errorf(`invalid sessionShareDestination %q: expected "auto", "gist", or "radius"`, s)
}

// sessionShareDestinationIn reads the raw settings key.
// present is false when the key is absent or the file is not a JSON object.
func sessionShareDestinationIn(raw []byte) (value string, present bool, err error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(bom.Strip(raw), &doc); err != nil {
		return "", false, err
	}
	v, ok := doc["sessionShareDestination"]
	if !ok {
		return "", false, nil
	}
	if string(bytes.TrimSpace(v)) == "null" {
		return "", true, invalidSessionShareDestination("")
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", true, invalidSessionShareDestination("")
	}
	if !validSessionShareDestination(s) {
		return "", true, invalidSessionShareDestination(s)
	}
	return s, true, nil
}

func invalidQuietStartup(shown string) error {
	if shown == "" {
		return errors.New(`invalid quietStartup: expected true, false, or "header"`)
	}
	return fmt.Errorf(`invalid quietStartup %s: expected true, false, or "header"`, shown)
}

// quietStartupIn reads the raw settings key.
// present is false when the key is absent or the file is not a JSON object.
func quietStartupIn(raw []byte) (value any, present bool, err error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(bom.Strip(raw), &doc); err != nil {
		return nil, false, err
	}
	v, ok := doc["quietStartup"]
	if !ok {
		return nil, false, nil
	}
	trimmed := bytes.TrimSpace(v)
	if string(trimmed) == "null" {
		return nil, true, invalidQuietStartup("null")
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err == nil {
		return b, true, nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		if s == "header" {
			return s, true, nil
		}
		return nil, true, invalidQuietStartup(strconv.Quote(s))
	}
	return nil, true, invalidQuietStartup(string(trimmed))
}

func fillPackages(b []byte, cfg *Config) {
	if len(bytes.TrimSpace(b)) == 0 {
		return
	}
	var extra struct {
		Packages                   []PackageEntry  `json:"packages"`
		Extensions                 []string        `json:"extensions"`
		Skills                     []string        `json:"skills"`
		Prompts                    []string        `json:"prompts"`
		Themes                     []string        `json:"themes"`
		NpmCommand                 []string        `json:"npmCommand"`
		SelfUpdateCommand          []string        `json:"selfUpdateCommand"`
		DefaultTools               json.RawMessage `json:"defaultTools"`
		EnabledModels              json.RawMessage `json:"enabledModels"`
		Warnings                   map[string]any  `json:"warnings"`
		FullscreenScrollbar        json.RawMessage `json:"fullscreenScrollbar"`
		FullscreenWheelScrollLines json.RawMessage `json:"fullscreenWheelScrollLines"`
		Compaction                 json.RawMessage `json:"compaction"`
		Container                  json.RawMessage `json:"container"`
		Codemode                   json.RawMessage `json:"codemode"`
	}
	if err := json.Unmarshal(bom.Strip(b), &extra); err != nil {
		return
	}
	cfg.Packages = extra.Packages
	cfg.Extensions = extra.Extensions
	cfg.Skills = extra.Skills
	cfg.Prompts = extra.Prompts
	cfg.Themes = extra.Themes
	cfg.NpmCommand = extra.NpmCommand
	cfg.SelfUpdateCommand = extra.SelfUpdateCommand
	if extra.DefaultTools != nil {
		var tools []string
		if json.Unmarshal(extra.DefaultTools, &tools) == nil {
			cfg.DefaultTools = &tools
		}
	}
	if extra.EnabledModels == nil {
		cfg.EnabledModels = nil
	} else {
		var ids []string
		if json.Unmarshal(extra.EnabledModels, &ids) == nil {
			cfg.EnabledModels = ids
		}
	}
	if extra.Warnings != nil {
		cfg.Warnings = extra.Warnings
	}
	if extra.FullscreenScrollbar != nil {
		var v any
		if json.Unmarshal(extra.FullscreenScrollbar, &v) == nil {
			cfg.FullscreenScrollbar = v
		}
	}
	if extra.FullscreenWheelScrollLines != nil {
		var v any
		if json.Unmarshal(extra.FullscreenWheelScrollLines, &v) == nil {
			cfg.FullscreenWheelScrollLines = v
		}
	}
	if extra.Compaction != nil {
		var nested CompactionSettings
		if json.Unmarshal(extra.Compaction, &nested) == nil {
			if nested.Enabled != nil {
				cfg.Compaction.Enabled = nested.Enabled
			}
			if nested.ReserveTokens > 0 {
				cfg.Compaction.ReserveTokens = nested.ReserveTokens
			}
			if nested.KeepRecentTokens > 0 {
				cfg.Compaction.KeepRecentTokens = nested.KeepRecentTokens
			}
			if nested.ModelOverrides != nil {
				cfg.Compaction.ModelOverrides = nested.ModelOverrides
			}
			applyNestedCompaction(cfg)
		}
	}
	if extra.Container != nil {
		var nested ContainerSettings
		if json.Unmarshal(extra.Container, &nested) == nil {
			cfg.Container = nested
		}
	}
	if extra.Codemode != nil {
		var nested CodemodeSettings
		if json.Unmarshal(extra.Codemode, &nested) == nil {
			if nested.Mode != "" {
				cfg.Codemode.Mode = nested.Mode
			}
			if nested.InlineBudget != nil {
				n := *nested.InlineBudget
				cfg.Codemode.InlineBudget = &n
			}
		}
	}
}

// Save writes settings.json, merging with any existing file so extra keys
// (and packages/extensions) are not dropped. The read-merge-write holds a
// file lock and retries while another writer holds it. Legacy keys are
// rewritten in the saved file.
func Save(configDir string, cfg Config) error {
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	(&cfg).ensureAnalyticsTrackingID()
	path := filepath.Join(configDir, "settings.json")
	return modifySettingsLocked(path, func(current []byte) ([]byte, error) {
		existing := map[string]any{}
		if len(bytes.TrimSpace(current)) > 0 && json.Unmarshal(bom.Strip(current), &existing) == nil && existing != nil {
			migrateSettings(existing)
		}
		if existing == nil {
			existing = map[string]any{}
		}
		mergeSaveMap(existing, cfg)
		b, err := json.MarshalIndent(existing, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(b, '\n'), nil
	})
}

func mergeSaveMap(existing map[string]any, cfg Config) {
	dp, dm := cfg.DefaultProvider, cfg.DefaultModel
	if dp == "" {
		dp = cfg.Provider
	}
	if dm == "" {
		dm = cfg.Model
	}
	existing["defaultProvider"] = dp
	existing["defaultModel"] = dm
	existing["theme"] = cfg.Theme
	existing["thinking"] = cfg.Thinking
	if n := explicitContextWindow(cfg.ContextWindow); n > 0 {
		existing["contextWindow"] = n
	} else {
		delete(existing, "contextWindow")
	}
	existing["compaction"] = map[string]any{
		"enabled":          cfg.CompactionEnabled(),
		"reserveTokens":    cfg.ReserveTokens,
		"keepRecentTokens": cfg.KeepRecentTokens,
	}
	if len(cfg.Compaction.ModelOverrides) > 0 {
		comp, _ := existing["compaction"].(map[string]any)
		comp["modelOverrides"] = cfg.Compaction.ModelOverrides
		existing["compaction"] = comp
	}
	existing["compactionEnabled"] = cfg.CompactionEnabled()
	existing["compactionReserveTokens"] = cfg.ReserveTokens
	existing["compactionKeepRecentTokens"] = cfg.KeepRecentTokens
	existing["steeringMode"] = cfg.SteeringMode
	existing["followUpMode"] = cfg.FollowUpMode
	existing["lastChangelogVersion"] = cfg.LastChangelogVersion
	existing["collapseChangelog"] = cfg.CollapsedChangelog()
	existing["enableInstallTelemetry"] = cfg.InstallTelemetryEnabled()
	existing["doubleEscapeAction"] = cfg.DoubleEscape()
	existing["treeFilterMode"] = cfg.TreeFilter()
	existing["tuiMode"] = cfg.TuiMode()
	existing["fullscreenExitOutput"] = cfg.FullscreenExit()
	existing["defaultProjectTrust"] = cfg.ProjectTrustDefault()
	if cfg.EnabledModels == nil {
		delete(existing, "enabledModels")
	} else {
		existing["enabledModels"] = cfg.EnabledModels
	}
	existing["retry"] = map[string]any{
		"enabled":         cfg.RetryEnabled(),
		"maxRetries":      cfg.RetryMaxRetries(),
		"baseDelayMs":     cfg.RetryBaseDelayMs(),
		"maxAgentDelayMs": cfg.RetryMaxAgentDelayMs(),
	}
	if cfg.Retry.Provider != nil {
		retry, _ := existing["retry"].(map[string]any)
		retry["provider"] = cfg.Retry.Provider
		existing["retry"] = retry
	}
	if cfg.Packages != nil {
		existing["packages"] = cfg.Packages
	}
	if cfg.Extensions != nil {
		existing["extensions"] = cfg.Extensions
	}
	if cfg.Skills != nil {
		existing["skills"] = cfg.Skills
	}
	if cfg.Prompts != nil {
		existing["prompts"] = cfg.Prompts
	}
	if cfg.Themes != nil {
		existing["themes"] = cfg.Themes
	}
	if cfg.NpmCommand != nil {
		existing["npmCommand"] = cfg.NpmCommand
	}
	if cfg.SelfUpdateCommand != nil {
		existing["selfUpdateCommand"] = cfg.SelfUpdateCommand
	}
	if cfg.ShellPath != "" {
		existing["shellPath"] = cfg.ShellPath
	}
	if cfg.DefaultTools != nil {
		existing["defaultTools"] = *cfg.DefaultTools
	}
	if cfg.Codemode.Mode != "" || cfg.Codemode.InlineBudget != nil {
		codemode := map[string]any{}
		if cfg.Codemode.Mode != "" {
			codemode["mode"] = cfg.Codemode.Mode
		}
		if cfg.Codemode.InlineBudget != nil {
			codemode["inlineBudget"] = *cfg.Codemode.InlineBudget
		}
		existing["codemode"] = codemode
	}
	if cfg.SessionDir != "" {
		existing["sessionDir"] = cfg.SessionDir
	}
	if cfg.QuietStartupFlag != nil {
		existing["quietStartup"] = cfg.QuietStartupFlag
	}
	if cfg.HTTPProxy != "" {
		existing["httpProxy"] = cfg.HTTPProxy
	}
	if cfg.EnableSkillCommands != nil {
		existing["enableSkillCommands"] = *cfg.EnableSkillCommands
	}
	if cfg.HideThinkingBlock != nil {
		existing["hideThinkingBlock"] = *cfg.HideThinkingBlock
	}
	if cfg.ShowCacheMissNotices != nil {
		existing["showCacheMissNotices"] = *cfg.ShowCacheMissNotices
	}
	existing["cacheWarming"] = cfg.CacheWarmingMode()
	if cfg.ShellCommandPrefix != "" {
		existing["shellCommandPrefix"] = cfg.ShellCommandPrefix
	}
	if cfg.EditorPaddingX != nil {
		existing["editorPaddingX"] = *cfg.EditorPaddingX
	}
	if cfg.OutputPad != nil {
		existing["outputPad"] = *cfg.OutputPad
	}
	if cfg.AutocompleteMaxVisible != nil {
		existing["autocompleteMaxVisible"] = *cfg.AutocompleteMaxVisible
	}
	if cfg.ShowHardwareCursor != nil {
		existing["showHardwareCursor"] = *cfg.ShowHardwareCursor
	}
	if cfg.WebsocketConnectTimeoutMs != nil {
		existing["websocketConnectTimeoutMs"] = *cfg.WebsocketConnectTimeoutMs
	}
	if cfg.FullscreenScrollbar != nil {
		existing["fullscreenScrollbar"] = cfg.FullscreenScrollbar
	}
	if cfg.FullscreenCopyOnSelect != nil {
		existing["fullscreenCopyOnSelect"] = *cfg.FullscreenCopyOnSelect
	}
	if saved, ok := cfg.wheelScrollSaveValue(); ok {
		existing["fullscreenWheelScrollLines"] = saved
	}
	if cfg.EnableAnalytics != nil {
		existing["enableAnalytics"] = *cfg.EnableAnalytics
	}
	if cfg.TrackingID != "" {
		existing["trackingId"] = cfg.TrackingID
	}
	if cfg.DeviceID != "" {
		existing["deviceId"] = cfg.DeviceID
	}
	if cfg.Transport != "" {
		existing["transport"] = cfg.Transport
	}
	if cfg.HTTPIdleTimeoutMs != nil {
		existing["httpIdleTimeoutMs"] = *cfg.HTTPIdleTimeoutMs
	}
	if cfg.ModelThinkingLevels != nil {
		if len(cfg.ModelThinkingLevels) == 0 {
			delete(existing, "modelThinkingLevels")
		} else {
			existing["modelThinkingLevels"] = cfg.ModelThinkingLevels
		}
	}
	if validSessionShareDestination(cfg.SessionShareDestination) {
		existing["sessionShareDestination"] = cfg.SessionShareDestination
	}
	if cfg.Warnings != nil {
		existing["warnings"] = cfg.Warnings
	}
	if cfg.DefaultThinkingLevel != "" {
		existing["defaultThinkingLevel"] = cfg.DefaultThinkingLevel
	}
	if cfg.ThinkingDisplay != "" {
		existing["thinkingDisplay"] = cfg.ThinkingDisplay
	}
	if cfg.ExternalEditor != "" {
		existing["externalEditor"] = cfg.ExternalEditor
	}
	if cfg.Terminal.ShowImages != nil || cfg.Terminal.ImageWidthCells != nil || cfg.Terminal.Hyperlinks != nil ||
		cfg.Terminal.Images != nil || cfg.Terminal.ClearOnShrink != nil || cfg.Terminal.ShowTerminalProgress != nil ||
		cfg.Terminal.TrueColor != nil {
		term, _ := existing["terminal"].(map[string]any)
		if term == nil {
			term = map[string]any{}
		}
		if cfg.Terminal.ShowImages != nil {
			term["showImages"] = *cfg.Terminal.ShowImages
		}
		if cfg.Terminal.ImageWidthCells != nil {
			term["imageWidthCells"] = *cfg.Terminal.ImageWidthCells
		}
		if cfg.Terminal.Hyperlinks != nil {
			term["hyperlinks"] = cfg.Terminal.Hyperlinks
		}
		if cfg.Terminal.Images != nil {
			term["images"] = cfg.Terminal.Images
		}
		if cfg.Terminal.ClearOnShrink != nil {
			term["clearOnShrink"] = *cfg.Terminal.ClearOnShrink
		}
		if cfg.Terminal.ShowTerminalProgress != nil {
			term["showTerminalProgress"] = *cfg.Terminal.ShowTerminalProgress
		}
		if cfg.Terminal.TrueColor != nil {
			term["trueColor"] = cfg.Terminal.TrueColor
		}
		existing["terminal"] = term
	}
	if cfg.Images.BlockImages != nil || cfg.Images.AutoResize != nil {
		images, _ := existing["images"].(map[string]any)
		if images == nil {
			images = map[string]any{}
		}
		if cfg.Images.BlockImages != nil {
			images["blockImages"] = *cfg.Images.BlockImages
		}
		if cfg.Images.AutoResize != nil {
			images["autoResize"] = *cfg.Images.AutoResize
		}
		existing["images"] = images
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Markdown.Mermaid)) {
	case "off", "final", "streaming":
		md, _ := existing["markdown"].(map[string]any)
		if md == nil {
			md = map[string]any{}
		}
		md["mermaid"] = strings.ToLower(strings.TrimSpace(cfg.Markdown.Mermaid))
		existing["markdown"] = md
	}
	if indent := strings.TrimSpace(cfg.Markdown.CodeBlockIndent); indent != "" {
		md, _ := existing["markdown"].(map[string]any)
		if md == nil {
			md = map[string]any{}
		}
		md["codeBlockIndent"] = cfg.Markdown.CodeBlockIndent
		existing["markdown"] = md
	}
}
