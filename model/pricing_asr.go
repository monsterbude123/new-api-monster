package model

import "github.com/QuantumNous/new-api/pkg/jsplugin"

// perSecondASRModels is the code-level registry of ASR models that bill per
// second of recognized speech. It is the runtime carrier of the strategy
// table's "seconds schema configured" predicate (decision D-04): the
// seconds usage schema shown on the pricing page and the per-second
// settlement branch share this single source of truth. Family variants are
// added here by hand once operations configures their pricing.
var perSecondASRModels = map[string]struct{}{
	"fun-asr-realtime":      {},
	"seed-asr-realtime-2.0": {},
}

// IsPerSecondASRModel reports whether the model bills per second of speech.
// It is the explicit predicate of the ASR billing strategy table
// (service/asr_quota.go) and the pricing display assembly.
func IsPerSecondASRModel(modelName string) bool {
	_, ok := perSecondASRModels[modelName]
	return ok
}

// ASRSecondsUsageField returns the seconds usage-field schema shared by every
// per-second ASR model. The description names the billing subject + unit
// price so it labels the price input on the pricing page. 06-04 wires it
// into the pricing assembly; it lives beside the registry so per-second
// semantics keep one home.
func ASRSecondsUsageField() jsplugin.UsageFieldSchema {
	return jsplugin.UsageFieldSchema{
		Type:        "number",
		Unit:        "second",
		Description: jsplugin.LocalizedText{"en": "Speech recognition unit price", "zh": "语音识别单价"},
	}
}

// ASRSecondsUsageSchema returns the usage schema map a per-second ASR model
// is published with: one numeric seconds fact carried at USD per second by
// the model's ModelPrice.
func ASRSecondsUsageSchema() map[string]jsplugin.UsageFieldSchema {
	return map[string]jsplugin.UsageFieldSchema{
		"seconds": ASRSecondsUsageField(),
	}
}
