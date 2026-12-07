package dto

// AsrUsage carries the billable usage of one ASR realtime session from the
// relay pipe to settlement. It follows the RealtimeUsage precedent of plain
// JSON-tagged fields. Fields stay zero when the upstream never reported them.
type AsrUsage struct {
	// DurationSeconds is the billed speech duration when the upstream bills
	// the session by time.
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
	InputTokens     int     `json:"input_tokens,omitempty"`
	OutputTokens    int     `json:"output_tokens,omitempty"`
	// Source records where the tracked usage came from. Empty means the
	// session produced no usage at all and settlement must fall back to its
	// own estimation tier.
	Source string `json:"source,omitempty"`
}

// Usage provenance values for AsrUsage.Source. Upstream usage frames carry
// cumulative amounts, so the tracked value is always the latest observation
// or a later terminal override — never a sum.
const (
	// AsrUsageSourceStream marks usage tracked from mid-session cumulative
	// frames.
	AsrUsageSourceStream = "stream"
	// AsrUsageSourceFinal marks usage carried by the upstream terminal
	// frame, which supersedes every earlier observation.
	AsrUsageSourceFinal = "final"
)
