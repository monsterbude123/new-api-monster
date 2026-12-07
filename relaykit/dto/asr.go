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
	// ForwardedBytes counts the bytes the gateway forwarded upstream for
	// this session. It is a gateway-measured fact feeding the disconnect
	// fallback's byte tier (D-07); it stays zero when nothing was forwarded.
	ForwardedBytes int64 `json:"forwarded_bytes,omitempty"`
	// DeclaredSampleRate is the run-task sample rate the client declared, in
	// Hz. Audit only: the fallback estimate never reads it, because the
	// client controls the declaration (D-07 R1-B/W).
	DeclaredSampleRate int `json:"declared_sample_rate,omitempty"`
	// DeclaredFormat is the run-task audio format the client declared. It
	// gates the fallback byte tier's 16-bit-PCM whitelist (D-07).
	DeclaredFormat string `json:"declared_format,omitempty"`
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
