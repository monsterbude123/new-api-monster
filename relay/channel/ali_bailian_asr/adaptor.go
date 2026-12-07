package ali_bailian_asr

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

// ChannelName 管理台渠道类型显示名（constant.ChannelTypeAliBailianASR）。
const ChannelName = "Ali Bailian ASR"

// ModelList 内置模型预设；家族其余模型走渠道模型配置（数据驱动）。
var ModelList = []string{
	"fun-asr-realtime",
	"qwen-audio-3.1-asr-flash-streaming",
}

// defaultRegionHost 缺省华北2（北京）推理端点主机段；region 落渠道 BaseUrl 覆盖。
const defaultRegionHost = "cn-beijing.maas.aliyuncs.com/api-ws/v1/inference"

// Adaptor 实现 channel.Adaptor；DoResponse 管道由 plan 06-02 接管。
type Adaptor struct {
}

// bailianKey 是渠道 key 的单行 JSON 形态；多 key 渠道逐行存放，选中行整行进 info.ApiKey。
type bailianKey struct {
	APIKey      string `json:"api_key"`
	WorkspaceID string `json:"workspace_id"`
}

// parseBailianKey 解析选中 key 行；workspace_id 编在推理域名里，缺一不可。
func parseBailianKey(raw string) (bailianKey, error) {
	var key bailianKey
	if err := common.UnmarshalJsonStr(strings.TrimSpace(raw), &key); err != nil {
		return key, fmt.Errorf("ali bailian asr: key must be a JSON object with api_key and workspace_id: %w", err)
	}
	if key.APIKey == "" || key.WorkspaceID == "" {
		return key, errors.New("ali bailian asr: key JSON requires non-empty api_key and workspace_id")
	}
	return key, nil
}

// regionHostFromBaseURL 渠道 BaseUrl 承载 region 主机段（含路径），空则回缺省北京。
func regionHostFromBaseURL(baseURL string) string {
	host := strings.TrimSpace(baseURL)
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimPrefix(host, "wss://")
	host = strings.TrimSuffix(host, "/")
	if host == "" {
		return defaultRegionHost
	}
	return host
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	key, err := parseBailianKey(info.ApiKey)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("wss://%s.%s", key.WorkspaceID, regionHostFromBaseURL(info.ChannelBaseUrl)), nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	key, err := parseBailianKey(info.ApiKey)
	if err != nil {
		return err
	}
	req.Set("Authorization", "Bearer "+key.APIKey)
	return nil
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoWssRequest(a, c, info, requestBody)
}

// DoResponse 由 plan 06-02 接管：ASR 管道（透传 + usage 旁路计费）落地前显式拒绝。
func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	return nil, types.NewError(errors.New("ali bailian asr: response pipe not implemented (plan 06-02)"), types.ErrorCodeBadResponse)
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	return nil, errors.New("ali bailian asr: /v1/chat/completions endpoint not supported")
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	return nil, errors.New("ali bailian asr: /v1/messages endpoint not supported")
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	return nil, errors.New("ali bailian asr: gemini endpoint not supported")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return nil, errors.New("ali bailian asr: /v1/responses endpoint not supported")
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("ali bailian asr: /v1/rerank endpoint not supported")
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return nil, errors.New("ali bailian asr: /v1/embeddings endpoint not supported")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("ali bailian asr: /v1/audio/transcriptions endpoint not supported")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return nil, errors.New("ali bailian asr: images endpoint not supported")
}
