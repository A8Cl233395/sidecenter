package protocol

import (
	"encoding/json"
	"time"
)

// Connection-layer WebSocket heartbeat timings shared between Hub Server and PC Agent.
const (
	WSPingPeriod = 25 * time.Second
	WSPongWait   = 60 * time.Second
)

// Message types exchanged over WebSocket between PC Agent, Hub Server, and Web Display.
const (
	TypeStateSnapshot = "state_snapshot"
	TypeStateUpdate   = "state_update"
	TypeActionRequest = "action_request"
	TypeActionResult  = "action_result"
	TypeNotify        = "notify"
	TypeNotifyDismiss = "notify_dismiss"
	TypePCStatus      = "pc_status"
	TypeDisplayActive = "display_active"
)

// Message is the unified wire envelope across all three tiers.
type Message struct {
	Type      string          `json:"type"`
	RequestID string          `json:"requestId,omitempty"`
	Plugin    string          `json:"plugin,omitempty"`
	Action    string          `json:"action,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	OK        bool            `json:"ok,omitempty"`
	Error     string          `json:"error,omitempty"`
	Timestamp int64           `json:"ts,omitempty"`
}

// StateSnapshot is sent to newly connected Display clients so they render immediately.
type StateSnapshot struct {
	PCConnected bool                       `json:"pcConnected"`
	States      map[string]json.RawMessage `json:"states"`
}

// PCStatus notifies Display clients when the PC Agent connects or disconnects.
type PCStatus struct {
	Connected bool `json:"connected"`
}

// DisplayActive notifies the PC Agent whether at least one Display client is currently connected.
type DisplayActive struct {
	Active bool `json:"active"`
}

// NotifyAction defines a clickable action attached to a pushed notification (body click or button).
type NotifyAction struct {
	Label        string          `json:"label,omitempty"`
	Plugin       string          `json:"plugin,omitempty"`
	Action       string          `json:"action,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	NavigateSlot string          `json:"navigateSlot,omitempty"` // target center slotId (e.g. "media-smtc:center") or pluginId
}

// Notification is pushed to Web Display clients as a sliding interactive popup banner.
type Notification struct {
	ID         string         `json:"id"`
	Plugin     string         `json:"plugin,omitempty"`
	Source     string         `json:"source,omitempty"`     // e.g. app name ("WINDOWS", "WECHAT")
	Title      string         `json:"title"`
	Body       string         `json:"body,omitempty"`
	Level      string         `json:"level,omitempty"`      // "info" | "ok" | "warn" | "danger"
	DurationMs int            `json:"durationMs,omitempty"` // 0 = default (6000ms), <0 = sticky
	Click      *NotifyAction  `json:"click,omitempty"`      // invoked when clicking the popup body
	Actions    []NotifyAction `json:"actions,omitempty"`    // optional inline action buttons
	Timestamp  int64          `json:"ts,omitempty"`
}

// NotifyDismiss requests Web Display clients to dismiss a notification by ID.
type NotifyDismiss struct {
	ID string `json:"id"`
}

// MustMarshal marshals v to json.RawMessage, panicking only on unmarshalable types.
func MustMarshal(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
