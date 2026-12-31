package subs

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/al2m/v2-cli/internal/db"
)

func b64(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}

func TestVLESSGRPCReality(t *testing.T) {
	uri := "vless://11111111-2222-3333-4444-555555555555@vpn.example.com:443" +
		"?type=grpc&security=reality&sni=cdn.example.org&fp=chrome" +
		"&pbk=PUBKEY123&sid=a1b2&spx=%2F&serviceName=grpc.svc&authority=auth.ex&mode=gun" +
		"#DE%20gRPC"
	node := ParseURI(uri)
	if node == nil {
		t.Fatal("expected non-nil node")
	}
	if node.Protocol != "vless" || node.UUID != "11111111-2222-3333-4444-555555555555" ||
		node.Address != "vpn.example.com" || node.Port != 443 || node.Network != "grpc" ||
		node.Security != "reality" || node.SNI != "cdn.example.org" || node.PBK != "PUBKEY123" ||
		node.SID != "a1b2" || node.ServiceName != "grpc.svc" || node.Authority != "auth.ex" ||
		node.Remarks != "DE gRPC" || node.IsHeader {
		t.Fatalf("unexpected node: %+v", node)
	}
}

func TestVLESSXHTTPExtraJSON(t *testing.T) {
	extra := `{"scMaxEachPostBytes":1000000,"noSSEHeader":true}`
	uri := "vless://aaaa-bbbb@x.example.com:8443?type=xhttp&security=tls&sni=x.example.com&path=%2Fapi&host=cdn.x.com&mode=auto&extra=" +
		url.QueryEscape(extra) + "#NL%20xhttp"
	node := ParseURI(uri)
	if node == nil {
		t.Fatal("expected node")
	}
	if node.Network != "xhttp" || node.Security != "tls" || node.Path != "/api" ||
		node.Host != "cdn.x.com" || node.Mode != "auto" || !strings.Contains(node.Extra, "scMaxEachPostBytes") {
		t.Fatalf("unexpected node: %+v", node)
	}
}

func TestTrojanVMessSS(t *testing.T) {
	tr := ParseURI("trojan://secretpass@tr.example.com:443?security=tls&sni=tr.example.com#FI%20Trojan")
	if tr == nil || tr.Protocol != "trojan" || tr.UUID != "secretpass" || tr.Port != 443 || tr.Remarks != "FI Trojan" {
		t.Fatalf("bad trojan: %+v", tr)
	}

	vmPayload, _ := json.Marshal(map[string]any{
		"v": "2", "ps": "US VMess", "add": "vm.example.com", "port": "443",
		"id": "vmess-uuid-001", "net": "ws", "host": "ws.example.com", "path": "/ws",
		"tls": "tls", "sni": "vm.example.com",
	})
	vm := ParseURI("vmess://" + b64(string(vmPayload)))
	if vm == nil || vm.Protocol != "vmess" || vm.UUID != "vmess-uuid-001" || vm.Network != "ws" || vm.Remarks != "US VMess" {
		t.Fatalf("bad vmess: %+v", vm)
	}

	ss := ParseURI("ss://" + b64("aes-256-gcm:my-ss-pass") + "@ss.example.com:8388#SS%20Node")
	if ss == nil || ss.Protocol != "shadowsocks" || ss.Method != "aes-256-gcm" || ss.UUID != "my-ss-pass" || ss.Port != 8388 || ss.Remarks != "SS Node" {
		t.Fatalf("bad ss: %+v", ss)
	}
}

func TestDummyHeadersAndSubBody(t *testing.T) {
	for _, tc := range []struct {
		host string
		port int
		want bool
	}{
		{"hi", 1, true},
		{"info", 443, true},
		{"0.0.0.0", 443, true},
		{"127.0.0.1", 443, true},
		{"", 443, true},
		{"vpn.example.com", 70000, true},
		{"vpn.example.com", 443, false},
		{"188.72.112.1", 443, false},
	} {
		if got := IsDummyNode(tc.host, tc.port); got != tc.want {
			t.Fatalf("IsDummyNode(%q, %d) = %v, want %v", tc.host, tc.port, got, tc.want)
		}
	}

	body := "vless://bad@host.example.com:notaport#Bad\nvless://good@vpn.example.com:443?type=tcp&security=tls#Good"
	parsed := ParseSubBody(body)
	if len(parsed) != 1 || parsed[0].Remarks != "Good" {
		t.Fatalf("unexpected ParseSubBody: %+v", parsed)
	}
	b64Parsed := ParseSubBody(b64(body))
	if len(b64Parsed) != 1 || b64Parsed[0].Remarks != "Good" {
		t.Fatalf("unexpected b64 ParseSubBody: %+v", b64Parsed)
	}

	info := ParseUserinfo("upload=100; download=250; total=1000; expire=1799999999")
	if info.Upload != 100 || info.Download != 250 || info.Total != 1000 || info.Expire != 1799999999 {
		t.Fatalf("unexpected userinfo: %+v", info)
	}
	if got := DecodeProfileTitle("base64:" + b64("Мой VPN")); got != "Мой VPN" {
		t.Fatalf("title = %q", got)
	}
	if got := DecodeProfileTitle("Plain Title"); got != "Plain Title" {
		t.Fatalf("plain title = %q", got)
	}
}

func TestStoreAddUpdateDelete(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	if err := db.InitDB(dbPath); err != nil {
		t.Fatal(err)
	}
	var gotHWID string
	var gotOS string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHWID = r.Header.Get("x-hwid")
		gotOS = r.Header.Get("x-device-os")
		w.Header().Set("profile-title", "base64:"+b64("Test Sub"))
		w.Header().Set("subscription-userinfo", "upload=10; download=20; total=100; expire=1800000000")
		_, _ = w.Write([]byte(b64("vless://hdr@info:1#Info\nvless://u1@node1.example.com:443?security=tls#Node1")))
	}))
	defer srv.Close()

	sub, cnt, err := AddSubscription(srv.URL, "", dbPath)
	if err != nil {
		t.Fatalf("AddSubscription error: %v", err)
	}
	if cnt != 1 || sub.Name != "Test Sub" || len(sub.Servers) != 2 || sub.Meta.Total != 100 {
		t.Fatalf("unexpected sub: %+v cnt=%d", sub, cnt)
	}
	if gotHWID == "" || gotOS != "Linux" {
		t.Fatalf("missing HWID headers: hwid=%q os=%q", gotHWID, gotOS)
	}
	if aid, _ := GetActiveSubID(dbPath); aid != sub.ID {
		t.Fatalf("active sub = %q, want %q", aid, sub.ID)
	}

	subs, total, errs, err := UpdateSubscription(sub.ID, dbPath)
	if err != nil || len(errs) != 0 || total != 1 || len(subs) != 1 {
		t.Fatalf("update failed: total=%d errs=%v err=%v", total, errs, err)
	}

	if err := DeleteSubscription(sub.ID, dbPath); err != nil {
		t.Fatal(err)
	}
	subsAfter, _ := ListSubscriptions(dbPath)
	if len(subsAfter) != 0 {
		t.Fatalf("expected 0 subs, got %d", len(subsAfter))
	}
	if aid, _ := GetActiveSubID(dbPath); aid != "" {
		t.Fatalf("expected empty active sub, got %q", aid)
	}
}
