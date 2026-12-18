package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
)

// MaxFrameLen is the maximum size of one framed payload.
const MaxFrameLen = 16 * 1024 * 1024

// Message type tags for the extension RPC (handshake, registration, tool
// invocation, events, shallow UI, lifecycle).
const (
	TypeHello                  = "hello"                    // ext -> host: announce { ExtName, APIVersion }
	TypeReady                  = "ready"                    // host -> ext: handshake accepted
	TypeInitialized            = "initialized"              // ext -> host: finished registering
	TypeRegisterTool           = "register_tool"            // ext -> host: { Name, Description, Schema, optional exposure and prompt fields }
	TypeRegisterMCPServer      = "register_mcp_server"      // ext -> host: { Name, Args } same fields as one mcpServers entry
	TypeRegisterLoadout        = "register_loadout"         // ext -> host: this extension implements prepare_loadout
	TypeRegisterCommand        = "register_command"         // ext -> host: { Name, Description }
	TypeRegisterShortcut       = "register_shortcut"        // ext -> host: { Name, Description }
	TypeRegisterFlag           = "register_flag"            // ext -> host: { Name, Description, Args }
	TypeRegisterProvider       = "register_provider"        // ext -> host: { Name, Args }
	TypeUnregisterProvider     = "unregister_provider"      // ext -> host: { Name }
	TypeRegisterVirtualModel   = "register_virtual_model"   // ext -> host: { Args: provider, id, name, thinkingLevels, contextWindow, maxTokens, input }
	TypeUnregisterVirtualModel = "unregister_virtual_model" // ext -> host: { Args: provider, id }
	TypeRoute                  = "route"                    // host -> ext: { ID, Payload }
	TypeRouteResult            = "route_result"             // ext -> host: { ID, Payload, IsError, Result }
	TypeRouteAbort             = "route_abort"              // host -> ext: { ID }
	TypeSubscribe              = "subscribe"                // ext -> host: { Events }
	TypeToolCall               = "tool_call"                // host -> ext: { ID, Name, Args }
	TypeToolResult             = "tool_result"              // ext -> host: { ID, Result, IsError, optional structuredContent, usage }
	TypePrepareLoadout         = "prepare_loadout"          // host -> ext: { ID, Payload.names }
	TypePrepareLoadoutResult   = "prepare_loadout_result"   // ext -> host: { ID, Payload.names, Payload.guidelines }
	TypeCommand                = "command"                  // host -> ext: { Name, Text }
	TypeShortcut               = "shortcut"                 // host -> ext: { Name }
	TypeEvent                  = "event"                    // host -> ext: { ID, Event, Payload }
	TypeEventResult            = "event_result"             // ext -> host: { ID, Payload }
	TypeGetFlag                = "get_flag"                 // ext -> host: { ID, Name }
	TypeFlagValue              = "flag_value"               // host -> ext: { ID, Payload }
	TypeOAuthLogin             = "oauth_login"              // host -> ext: { ID }
	TypeOAuthRefresh           = "oauth_refresh"            // host -> ext: { ID, Payload }
	TypeOAuthGetAPIKey         = "oauth_get_api_key"        // host -> ext: { ID, Payload }
	TypeOAuthResult            = "oauth_result"             // ext -> host: { ID, Payload }
	TypeRefreshModels          = "refresh_models"           // host -> ext: { ID }
	TypeRefreshModelsResult    = "refresh_models_result"    // ext -> host: { ID, Payload }
	TypeStreamStart            = "stream_start"             // host -> ext: { ID, Payload }
	TypeStreamEvent            = "stream_event"             // ext -> host: { ID, Event, Payload }
	TypeStreamAbort            = "stream_abort"             // host -> ext: { ID }
	TypeNotify                 = "notify"                   // ext -> host: { Text, Level }
	TypeStatusItem             = "status_line_item"         // ext -> host: { Name, Text }
	TypeUIRequest              = "ui_request"               // ext -> host: { ID, Name=method, Args }
	TypeUIResult               = "ui_result"                // host -> ext: { ID, Args }
	TypeSetActiveTools         = "set_active_tools"         // ext -> host: { Payload.names }
	TypeHostRequest            = "host_request"             // ext -> host: { ID, Name=method, Args }
	TypeHostResult             = "host_result"              // host -> ext: { ID, Args, IsError }
	TypeHostEvent              = "host_event"               // host -> ext: { ID, Name, Args }
	TypeHostEventResult        = "host_event_result"        // ext -> host: { ID, Args }
	TypePing                   = "ping"                     // host -> ext
	TypePong                   = "pong"                     // ext -> host
	TypeShutdown               = "shutdown"                 // host -> ext: terminate gracefully
	TypeShutdownRequest        = "shutdown_request"         // ext -> host: request process exit
)

// Message is the RPC envelope. Type selects which fields are meaningful.
type Message struct {
	Type string `json:"type"`

	ExtName    string `json:"extName,omitempty"`
	APIVersion int    `json:"apiVersion,omitempty"`

	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Schema      map[string]any `json:"schema,omitempty"`

	// Tool registration. Empty exposure means direct.
	Exposure         string         `json:"exposure,omitempty"`
	Namespace        string         `json:"namespace,omitempty"`
	Aliases          []string       `json:"aliases,omitempty"`
	Annotations      map[string]any `json:"annotations,omitempty"`
	OutputSchema     map[string]any `json:"outputSchema,omitempty"`
	ReachesTools     []string       `json:"reachesTools,omitempty"`
	PromptSnippet    string         `json:"promptSnippet,omitempty"`
	PromptGuidelines []string       `json:"promptGuidelines,omitempty"`

	ID      string         `json:"id,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
	Result  string         `json:"result,omitempty"`
	IsError bool           `json:"isError,omitempty"`
	// ToolCallID is the model-issued id of a tool_call, distinct from the RPC ID.
	ToolCallID        string          `json:"toolCallId,omitempty"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	Usage             map[string]any  `json:"usage,omitempty"`

	Events  []string       `json:"events,omitempty"`
	Event   string         `json:"event,omitempty"`
	Payload map[string]any `json:"payload,omitempty"`

	Text  string `json:"text,omitempty"`
	Level string `json:"level,omitempty"`
}

// WriteMessage encodes m as a length-prefixed JSON frame.
func WriteMessage(w io.Writer, m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > MaxFrameLen {
		return errors.New("protocol: frame exceeds max length")
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// ReadMessage reads one length-prefixed JSON frame.
func ReadMessage(r io.Reader) (Message, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Message{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n > MaxFrameLen {
		return Message{}, errors.New("protocol: frame exceeds max length")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return Message{}, err
	}
	var m Message
	if err := json.Unmarshal(buf, &m); err != nil {
		return Message{}, err
	}
	return m, nil
}
