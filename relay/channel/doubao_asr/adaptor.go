package doubao_asr

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/realtimepipe"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

// ChannelName 管理台渠道类型显示名（constant.ChannelTypeVolcDoubaoASR）。
const ChannelName = "Doubao ASR"

// ModelList 内置模型预设；豆包实时 ASR v2 家族其余模型走渠道模型配置。
var ModelList = []string{
	"seed-asr-realtime-2.0",
}

// defaultRealtimeEndpoint 豆包实时语音识别 v2 端点；渠道 BaseUrl 可覆盖主机段。
const defaultRealtimeEndpoint = "openspeech.bytedance.com/api/v3/speech-to-text/realtime"

// defaultEndpointPath BaseUrl 只给主机段时拼接的缺省端点路径。
const defaultEndpointPath = "/api/v3/speech-to-text/realtime"

// Adaptor 实现 channel.Adaptor；事件协议 FramePolicy/UsageTap 见 doubao_policy.go。
type Adaptor struct {
}

// realtimeEndpoint 渠道 BaseUrl 承载端点：空回缺省 openspeech 端点；仅主机段
// 拼缺省路径；带路径则整段替换（wss 化由 channel.DoWssRequest 统一处理）。
func realtimeEndpoint(baseURL string) string {
	base := strings.TrimSpace(baseURL)
	base = strings.TrimPrefix(base, "https://")
	base = strings.TrimPrefix(base, "http://")
	base = strings.TrimPrefix(base, "wss://")
	base = strings.TrimSuffix(base, "/")
	if base == "" {
		return "wss://" + defaultRealtimeEndpoint
	}
	if strings.Contains(base, "/") {
		return "wss://" + base
	}
	return "wss://" + base + defaultEndpointPath
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	return realtimeEndpoint(info.ChannelBaseUrl), nil
}

// SetupRequestHeader 注入握手鉴权头。豆包 key 非 JSON 形态，选中 key 行整值
// 直传 X-Api-Key 单头。
func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	if strings.TrimSpace(info.ApiKey) == "" {
		return errors.New("doubao asr: channel key is required")
	}
	req.Set("X-Api-Key", info.ApiKey)
	return nil
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoWssRequest(a, c, info, requestBody)
}

// DoResponse 接管：运行豆包事件管道。上游连接在 info.TargetWs（DoRequest 已
// 拨号），客户端连接在 info.ClientWs。上行事件零校验透传，tap 旁路采集
// usage.audio_duration_ms（毫秒累计 → DurationSeconds）与转写文本，上游
// error 事件经 EmitGatewayError 缝合成网关错误帧。
func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	if info == nil || info.ClientWs == nil || info.TargetWs == nil {
		return nil, types.NewError(errors.New("doubao asr: invalid websocket connection"), types.ErrorCodeBadResponse)
	}
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}

	tap := &doubaoUsageTap{}
	pipe := realtimepipe.New(realtimepipe.Config{
		Client:     info.ClientWs,
		Target:     info.TargetWs,
		Policy:     &doubaoFramePolicy{},
		Tap:        tap,
		ErrorFrame: buildDoubaoErrorFrame,
		ErrorKind:  doubaoErrorKind,
		Guards:     doubaoGuardConfig(),
	})
	tap.setPipe(pipe)

	pipeErr := pipe.Run(ctx)
	asrUsage, _ := tap.Usage()
	if pipeErr != nil {
		return &asrUsage, types.NewError(pipeErr, types.ErrorCodeBadResponse)
	}
	return &asrUsage, nil
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	return nil, errors.New("doubao asr: /v1/chat/completions endpoint not supported")
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	return nil, errors.New("doubao asr: /v1/messages endpoint not supported")
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	return nil, errors.New("doubao asr: gemini endpoint not supported")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return nil, errors.New("doubao asr: /v1/responses endpoint not supported")
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("doubao asr: /v1/rerank endpoint not supported")
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return nil, errors.New("doubao asr: /v1/embeddings endpoint not supported")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("doubao asr: /v1/audio/transcriptions endpoint not supported")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return nil, errors.New("doubao asr: images endpoint not supported")
}
