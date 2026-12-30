package types

type WebSocketCommand struct {
	Action string `json:"action"`
	Topic  string `json:"topic"`
}

type WebSocketMessage struct {
	Type    string     `json:"type"`
	Topic   string     `json:"topic,omitempty"`
	Data    *ChatEvent `json:"data,omitempty"`
	Message string     `json:"message,omitempty"`
}

// ChatEvent holds exactly one of its fields.
type ChatEvent struct {
	// Refresh means live delivery works now, so the app should load history.
	Refresh bool `json:"refresh,omitempty"`
	// Live is only ever false: the connection to Libredesk was lost.
	Live    *bool        `json:"live,omitempty"`
	Message *ChatMessage `json:"message,omitempty"`
}
