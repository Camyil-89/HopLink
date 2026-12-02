package cascade

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"github.com/apernet/quic-go"
)

type testHyStream struct {
	net.Conn
	reads int
}

func (s *testHyStream) StreamID() quic.StreamID    { return 0 }
func (s *testHyStream) Read(b []byte) (int, error) { s.reads++; return s.Conn.Read(b) }

func TestServerFirstSSHBannerSurvivesSNIInspection(t *testing.T) {
	// Reproduce the Hysteria hook -> dial -> copy sequence. The SSH client
	// waits for a server banner and sends no application data before it.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	sshDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			sshDone <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		_, err = io.WriteString(conn, "SSH-2.0-test-server\r\n")
		if err == nil {
			b := make([]byte, len("SSH-2.0-test-client\r\n"))
			_, err = io.ReadFull(conn, b)
		}
		sshDone <- err
	}()
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	stream := &testHyStream{Conn: server}
	rules, _ := LoadPatternsFromText("domain:unrelated.example")
	r := newEntryRouter("next:443", rules, Matcher{}, nil)
	done := make(chan error, 1)
	go func() {
		addr := listener.Addr().String()
		putback, err := r.TCP(stream, &addr)
		if err != nil {
			done <- err
			return
		}
		if len(putback) != 0 {
			done <- io.ErrUnexpectedEOF
			return
		}
		conn, err := r.TCPOut(addr)
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		banner := make([]byte, len("SSH-2.0-test-server\r\n"))
		_, err = io.ReadFull(conn, banner)
		if err == nil {
			_, err = stream.Write(banner)
		}
		if err == nil {
			b := make([]byte, len("SSH-2.0-test-client\r\n"))
			_, err = io.ReadFull(stream, b)
			if err == nil {
				_, err = conn.Write(b)
			}
		}
		done <- err
	}()
	_ = client.SetDeadline(time.Now().Add(3 * time.Second))
	banner := make([]byte, len("SSH-2.0-test-server\r\n"))
	if _, err := io.ReadFull(client, banner); err != nil {
		t.Fatalf("server banner blocked by sniffing: %v", err)
	}
	if string(banner) != "SSH-2.0-test-server\r\n" {
		t.Fatal("banner corrupted")
	}
	// The temporary sniffing deadline must not leak into the actual SSH stream.
	time.Sleep(250 * time.Millisecond)
	if _, err := io.WriteString(client, "SSH-2.0-test-client\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("SSH exchange: %v", err)
	}
	if err := <-sshDone; err != nil {
		t.Fatal(err)
	}
}

func TestTLSInspectionStillMatchesSNIAndPreservesBytes(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	rules, _ := LoadPatternsFromText("domain:vk.com")
	r := newEntryRouter("next:443", rules, Matcher{}, newChainOutbound(nil))
	hello := minimalTLSClientHello("api.vk.com")
	done := make(chan error, 1)
	go func() { _, err := client.Write(hello); done <- err }()
	addr := "192.0.2.1:443"
	got, err := r.TCP(&testHyStream{Conn: server}, &addr)
	if err != nil || !bytes.Equal(got, hello) {
		t.Fatalf("TLS bytes lost: %v", err)
	}
	if !r.pickLocal(addr) {
		t.Fatal("SNI route lost")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMatchingDestinationSkipsSniffing(t *testing.T) {
	for _, rule := range []string{"ip:192.0.2.0/24", "full:192.0.2.1"} {
		server, client := net.Pipe()
		stream := &testHyStream{Conn: server}
		rules, _ := LoadPatternsFromText(rule)
		r := newEntryRouter("next:443", rules, Matcher{}, newChainOutbound(nil))
		addr := "192.0.2.1:22"
		got, err := r.TCP(stream, &addr)
		server.Close()
		client.Close()
		if err != nil || len(got) != 0 || stream.reads != 0 || !r.pickLocal(addr) {
			t.Fatalf("known destination should not await TLS: %v", err)
		}
	}
}
