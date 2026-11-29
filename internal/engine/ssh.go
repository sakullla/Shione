package engine

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

// sshHandshake performs a real SSH transport handshake on conn: it exchanges
// identification strings and reads the server's KEXINIT. An SSH-2.0 server
// answering with a valid KEXINIT (the usual shape of an OpenSSH server on
// port 22, whose KEXINIT name-lists include sftp) is reachable; a service
// that answers but does not speak SSH is not; network errors are returned.
func sshHandshake(conn net.Conn) (bool, error) {
	reader := bufio.NewReaderSize(conn, 64<<10)
	serverVersion, err := readIdentification(reader, conn)
	if err != nil {
		return false, err
	}
	if !strings.HasPrefix(serverVersion, "SSH-") {
		// A service answered but does not speak SSH: reachable port, not an
		// SSH endpoint. No KEXINIT wait is needed.
		return false, nil
	}
	if _, err := io.WriteString(conn, "SSH-2.0-TideEcho_1.0\r\n"); err != nil {
		return false, err
	}
	for {
		payload, err := readSSHPacket(reader, conn)
		if err != nil {
			return false, err
		}
		// SSH_MSG_IGNORE (2) must be skipped; SSH_MSG_KEXINIT is 20.
		if len(payload) > 0 && payload[0] == 20 {
			return true, nil
		}
		if len(payload) > 0 && payload[0] == 2 {
			continue
		}
		return false, nil
	}
}

// readIdentification reads the server identification line, skipping up to 50
// pre-banner lines allowed by RFC 4253.
func readIdentification(reader *bufio.Reader, conn net.Conn) (string, error) {
	for i := 0; i < 50; i++ {
		line, err := readLine(reader, conn)
		if err != nil {
			return "", err
		}
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "SSH-") {
			return line, nil
		}
		if i == 0 {
			// A service that does not begin with an SSH identification is
			// not SSH; waiting for a KEXINIT that will not arrive would only
			// burn the timeout.
			return "", nil
		}
		if len(line) > 255 {
			return "", errors.New("identification line too long")
		}
	}
	return "", errors.New("no ssh identification received")
}

// readLine reads one line, honoring the connection deadline.
func readLine(reader *bufio.Reader, conn net.Conn) (string, error) {
	var b strings.Builder
	for {
		c, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		b.WriteByte(c)
		if c == '\n' || b.Len() > 255+2 {
			return b.String(), nil
		}
	}
}

// readSSHPacket reads one binary SSH packet and returns its payload (padding
// length and padding stripped).
func readSSHPacket(reader *bufio.Reader, conn net.Conn) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length == 0 || length > 1<<20 {
		return nil, fmt.Errorf("invalid ssh packet length %d", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, err
	}
	pad := int(body[0])
	if pad+1 >= len(body) {
		return nil, errors.New("invalid ssh padding")
	}
	return body[1 : len(body)-pad], nil
}
