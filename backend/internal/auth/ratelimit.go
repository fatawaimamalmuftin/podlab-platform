package auth

import (
	"net"
	"strings"

	"github.com/gin-gonic/gin"
)

// renderClientIP returns the final address in Render's X-Forwarded-For
// chain when it is valid. A malformed final address falls back to the socket peer.
func renderClientIP(value string) string {
	parts := strings.Split(value, ",")
	if len(parts) == 0 {
		return ""
	}
	ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1]))
	if ip == nil {
		return ""
	}
	return ip.String()
}

// rateLimitClientIP resolves the address used by request rate limiters.
// Forwarded headers are trusted only when the matching managed ingress option
// is explicitly enabled. All forwarded headers remain untrusted by default.
func rateLimitClientIP(c *gin.Context, trustRenderIngress, trustVercelIngress bool) string {
	if trustVercelIngress {
		if forwardedIP := vercelClientIP(c.GetHeader("X-Forwarded-For")); forwardedIP != "" {
			return forwardedIP
		}
	}

	clientIP := c.ClientIP()
	if trustRenderIngress {
		// Render's managed ingress appends the visitor address to this chain.
		// Do not enable this outside Render's public ingress.
		if forwardedIP := renderClientIP(c.GetHeader("X-Forwarded-For")); forwardedIP != "" {
			clientIP = forwardedIP
		}
	}
	return clientIP
}

func vercelClientIP(value string) string {
	// Vercel documents X-Forwarded-For as a single client public IP and
	// overwrites it at ingress to prevent spoofing. Reject proxy chains.
	if strings.Contains(value, ",") {
		return ""
	}
	ip := net.ParseIP(strings.TrimSpace(value))
	if ip == nil {
		return ""
	}
	return ip.String()
}
