package ali_bailian_asr

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURL(t *testing.T) {
	adaptor := &Adaptor{}
	tests := []struct {
		name    string
		apiKey  string
		baseURL string
		want    string
		wantErr bool
	}{
		{
			name:    "workspace join default region",
			apiKey:  `{"api_key":"sk-test","workspace_id":"ws123"}`,
			baseURL: "",
			want:    "wss://ws123.cn-beijing.maas.aliyuncs.com/api-ws/v1/inference",
		},
		{
			name:    "region from base url",
			apiKey:  `{"api_key":"sk-test","workspace_id":"ws-intl"}`,
			baseURL: "ap-southeast-1.maas.aliyuncs.com/api-ws/v1/inference/",
			want:    "wss://ws-intl.ap-southeast-1.maas.aliyuncs.com/api-ws/v1/inference",
		},
		{
			name:    "https prefix stripped",
			apiKey:  `{"api_key":"sk-test","workspace_id":"ws1"}`,
			baseURL: "https://cn-beijing.maas.aliyuncs.com/api-ws/v1/inference",
			want:    "wss://ws1.cn-beijing.maas.aliyuncs.com/api-ws/v1/inference",
		},
		{
			name:    "invalid key json rejected",
			apiKey:  "not-json",
			baseURL: "",
			wantErr: true,
		},
		{
			name:    "missing workspace_id rejected",
			apiKey:  `{"api_key":"sk-test"}`,
			baseURL: "",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &common.RelayInfo{ChannelMeta: &common.ChannelMeta{ApiKey: tt.apiKey, ChannelBaseUrl: tt.baseURL}}
			got, err := adaptor.GetRequestURL(info)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "ali bailian asr")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSetupRequestHeaderBearer(t *testing.T) {
	adaptor := &Adaptor{}
	info := &common.RelayInfo{ChannelMeta: &common.ChannelMeta{ApiKey: `{"api_key":"sk-upstream","workspace_id":"ws123"}`}}
	header := make(http.Header)
	require.NoError(t, adaptor.SetupRequestHeader(nil, &header, info))
	assert.Equal(t, "Bearer sk-upstream", header.Get("Authorization"))

	bad := &common.RelayInfo{ChannelMeta: &common.ChannelMeta{ApiKey: "broken"}}
	header = make(http.Header)
	require.Error(t, adaptor.SetupRequestHeader(nil, &header, bad))
}
