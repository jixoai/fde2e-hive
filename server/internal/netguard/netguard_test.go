package netguard

import (
	"net"
	"testing"
)

func TestIsPublicIP(t *testing.T) {
	private := []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"100.64.0.1", "198.18.0.1", "192.0.2.1", "::1", "fc00::1", "fe80::1", "2001:db8::1",
	}
	for _, raw := range private {
		if IsPublicIP(net.ParseIP(raw)) {
			t.Errorf("%s accepted as public", raw)
		}
	}
	public := []string{"93.184.216.34", "1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"}
	for _, raw := range public {
		if !IsPublicIP(net.ParseIP(raw)) {
			t.Errorf("%s rejected as public", raw)
		}
	}
	if IsPublicIP(nil) {
		t.Error("nil accepted as public")
	}
}
