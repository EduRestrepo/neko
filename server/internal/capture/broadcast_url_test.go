package capture

import "testing"

func TestValidateBroadcastURL(t *testing.T) {
	valid := []string{
		"rtmp://a.rtmp.youtube.com/live2/xxxx-yyyy",
		"rtmps://live-api-s.facebook.com:443/rtmp/key123",
		"srt://stream.example.com:9000?streamid=live",
	}
	for _, u := range valid {
		if err := ValidateBroadcastURL(u); err != nil {
			t.Errorf("ValidateBroadcastURL(%q) unexpected error: %v", u, err)
		}
	}

	invalid := []string{
		"",
		"rtmp://example.com/live' ! filesink location=/tmp/pwn #",
		"rtmp://example.com/live key",
		"rtmp://example.com/live\"quoted",
		"rtmp://example.com/live!bang",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"rtmp://",
	}
	for _, u := range invalid {
		if err := ValidateBroadcastURL(u); err == nil {
			t.Errorf("ValidateBroadcastURL(%q) = nil, want error", u)
		}
	}
}
