package notifications

import (
	"errors"
	"testing"
)

// TestValidateAgentEventConfig 覆盖 Agent 事件渠道的地址与密钥校验，以及其他渠道不受影响。
func TestValidateAgentEventConfig(t *testing.T) {
	// valid 是合法配置。
	valid := `{"webhook_url":"https://agent.example/hook","secret":"0123456789abcdef"}`
	// err 是本步骤期望检查的错误。
	if err := validateAgentEventConfig("agent_event", valid); err != nil {
		t.Fatal(err)
	}
	// err 是本步骤期望检查的错误。
	if err := validateAgentEventConfig("webhook", "{"); err != nil {
		t.Fatal(err)
	}
	// config 是应拒绝的配置。
	for _, config := range []string{"{", `{}`, `{"webhook_url":"ftp://x","secret":"0123456789abcdef"}`, `{"webhook_url":"http://x","secret":"short"}`} {
		// err 是本步骤期望检查的错误。
		if err := validateAgentEventConfig("agent_event", config); !errors.Is(err, ErrChannelInvalidInput) {
			t.Errorf("%s: %v", config, err)
		}
	}
}
