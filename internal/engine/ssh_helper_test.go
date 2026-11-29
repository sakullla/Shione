package engine

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"testing"
)

// startSSHTestServer returns an http URL whose host:port answers like an SSH
// server: a version banner and a KEXINIT packet whose name-lists mention
// sftp. When valid is false it answers with an HTTP-style banner instead.
func startSSHTestServer(t *testing.T, valid bool) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ssh: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if !valid {
					_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
					return
				}
				_, _ = io.WriteString(c, "SSH-2.0-OpenSSH_9.6\r\n")
				// Read the client identification.
				buf := make([]byte, 256)
				_, _ = c.Read(buf)
				payload := []byte{20}
				payload = append(payload, make([]byte, 16)...) // cookie
				payload = append(payload, []byte("curve25519-sha256,ext-info-c\x00"+
					"ssh-ed25519\x00aes128-ctr\x00hmac-sha2-256\x00none\x00none\x00\x00\x00\x00\x00\x00\x00\x00\x00sftp")...)
				pad := 8 - (len(payload)+1)%8
				if pad < 4 {
					pad += 8
				}
				total := 1 + len(payload) + pad
				var header [4]byte
				binary.BigEndian.PutUint32(header[:], uint32(total))
				_, _ = c.Write(header[:])
				packet := append([]byte{byte(pad)}, payload...)
				packet = append(packet, make([]byte, pad)...)
				_, _ = c.Write(packet)
			}(conn)
		}
	}()
	return fmt.Sprintf("http://%s/", ln.Addr().String())
}

// startBannerServer serves a fixed banner on every accepted connection and
// closes it, returning an http URL for the listener.
func startBannerServer(t *testing.T, banner string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen banner: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(conn, banner)
			_ = conn.Close()
		}
	}()
	return fmt.Sprintf("http://%s/", ln.Addr().String())
}
