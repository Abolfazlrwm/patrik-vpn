package xray

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/patrikvpn/patrik-vpn/networking/vpnconfig"
)

// TestVLESSUDPRoundTrip sends UDP datagrams through a client xray (local UDP
// inbound) and a server xray (VLESS+TLS) to a UDP echo service, as WireGuard
// does in production, using the real xray binary.
func TestVLESSUDPRoundTrip(t *testing.T) {
	bin, err := FindBinary(os.Getenv("PATRIK_XRAY_BIN"))
	if err != nil {
		if os.Getenv("PATRIK_REQUIRE_INTEGRATION") == "1" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	if os.Getenv("PATRIK_XRAY_DEBUG") == "1" {
		LogLevel = "debug"
		defer func() { LogLevel = "warning" }()
	}
	echo, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := echo.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = echo.WriteTo(buf[:n], from)
		}
	}()
	echoPort := echo.LocalAddr().(*net.UDPAddr).Port

	dir := t.TempDir()
	cert, key := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	writeSelfSigned(t, cert, key)
	serverPort, _ := FreePort("tcp")
	uuid := "0b1c5e1e-7c1c-4e1c-9c1c-1c1c1c1c1c1c"
	scfg, err := ServerConfig(ServerOptions{Listen: "127.0.0.1", Port: serverPort, UUID: uuid, Security: "tls", Network: "tcp",
		WGPort: echoPort, CertFile: cert, KeyFile: key})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := Start(bin, scfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = srv.Stop()
		if t.Failed() {
			t.Logf("server output:\n%s", srv.Output())
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.WaitListening(ctx, "tcp", serverPort); err != nil {
		t.Fatal(err)
	}
	localPort, _ := FreePort("udp")
	ccfg, err := ClientConfig(&vpnconfig.VLESS{Address: "127.0.0.1", Port: serverPort, UUID: uuid, Security: "tls", Network: "tcp",
		ServerName: "node.test", CACertificatePEM: string(mustRead(t, cert))}, localPort, "127.0.0.1:"+strconv.Itoa(echoPort))
	if err != nil {
		t.Fatal(err)
	}
	cli, err := Start(bin, ccfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cli.Stop()
		if t.Failed() {
			t.Logf("client config:\n%s\nclient output:\n%s", ccfg, cli.Output())
		}
	}()
	if err := cli.WaitListening(ctx, "udp", localPort); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("udp", "127.0.0.1:"+strconv.Itoa(localPort))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	buf := make([]byte, 64)
	for attempt := 0; attempt < 10; attempt++ {
		_, _ = conn.Write([]byte("patrik-udp-probe"))
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		n, err := conn.Read(buf)
		if err == nil && string(buf[:n]) == "patrik-udp-probe" {
			return
		}
	}
	t.Fatal("no UDP echo through VLESS")
}
