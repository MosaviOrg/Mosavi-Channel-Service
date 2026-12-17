package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
)

func sourceOf(t *testing.T, trusted string, headers map[string]string) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/internal/v1/links/preview", nil)
	for k, v := range headers {
		c.Request.Header.Set(k, v)
	}
	return previewSource(c, trusted)
}

// A forged XFF / X-Real-IP cannot form an independent source key (cannot bypass, nor push others into a blocked source).
func TestPreviewSourceIgnoresSpoofableHeaders(t *testing.T) {
	h := map[string]string{"X-Forwarded-For": "203.0.113.9, 10.0.0.1", "X-Real-IP": "203.0.113.10"}
	if got := sourceOf(t, "", h); got != service.PreviewSourceUnknown {
		t.Fatalf("expected unknown source when no trusted header is configured, got %s", got)
	}
	if got := sourceOf(t, "X-Mosavi-Client-IP", h); got != service.PreviewSourceUnknown {
		t.Fatalf("expected unknown source when the trusted header is missing, got %s", got)
	}
}

func TestPreviewSourceTrustedHeader(t *testing.T) {
	if got := sourceOf(t, "X-Mosavi-Client-IP", map[string]string{"X-Mosavi-Client-IP": " 198.51.100.7 "}); got != "ip:198.51.100.7" {
		t.Fatalf("expected the trusted header to be used as the source, got %s", got)
	}
	if got := sourceOf(t, "X-Mosavi-Client-IP", map[string]string{"X-Mosavi-Client-IP": "198.51.100.7, 1.2.3.4"}); got != service.PreviewSourceUnknown {
		t.Fatalf("expected unknown source when the trusted header is not a single valid IP, got %s", got)
	}
}

func TestPreviewSourceIPv6Slash64(t *testing.T) {
	a := sourceOf(t, "X-Mosavi-Client-IP", map[string]string{"X-Mosavi-Client-IP": "2001:db8:1:2:aaaa::1"})
	b := sourceOf(t, "X-Mosavi-Client-IP", map[string]string{"X-Mosavi-Client-IP": "2001:db8:1:2:ffff::9"})
	c := sourceOf(t, "X-Mosavi-Client-IP", map[string]string{"X-Mosavi-Client-IP": "2001:db8:1:3::1"})
	if a != b || a != "ip6:2001:db8:1:2::/64" || a == c {
		t.Fatalf("IPv6 should be merged by /64: a=%s b=%s c=%s", a, b, c)
	}
	if v4 := sourceOf(t, "X-Mosavi-Client-IP", map[string]string{"X-Mosavi-Client-IP": "::ffff:198.51.100.7"}); v4 != "ip:198.51.100.7" {
		t.Fatalf("an IPv4-mapped address should be counted as IPv4: %s", v4)
	}
}
