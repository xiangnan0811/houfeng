package notify

import (
	"encoding/json"
	"io"
)

func decodeBoundedProviderResponse(body io.Reader, target any, maxBytes int64) bool {
	if body == nil || target == nil {
		return false
	}
	payload, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil || len(payload) == 0 || int64(len(payload)) > maxBytes {
		return false
	}
	return json.Unmarshal(payload, target) == nil
}

func classifyClosedProviderCode(code int) (SendFailureClass, bool) {
	switch {
	case code == 408, code == 425, code == 429, code >= 500 && code <= 599:
		return SendFailureTemporary, true
	case code >= 400 && code <= 499:
		return SendFailurePermanent, true
	default:
		return "", false
	}
}

func classifyProviderHTTPStatus(status int) (SendFailureClass, bool) {
	if status >= 200 && status <= 299 {
		return "", false
	}
	if class, closed := classifyClosedProviderCode(status); closed {
		return class, true
	}
	return SendFailureUnknown, true
}
