// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package email_provider_smtp

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wneessen/go-mail"

	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/email/email_dto"
	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
)

var (
	errTestTimeout = errors.New("test timeout elapsed")
)

func TestSMTPProvider_BuildMessageSetsReplyTo(t *testing.T) {
	t.Parallel()

	provider := &SMTPProvider{fromEmail: "noreply@example.com"}

	message, err := provider.buildMessage(&email_dto.SendParams{
		To: []string{"to@example.com"}, ReplyTo: []string{"visitor@example.org"}, Subject: "Hi", BodyPlain: "hello",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"<visitor@example.org>"}, message.GetAddrHeaderString(mail.HeaderReplyTo))

	_, err = provider.buildMessage(&email_dto.SendParams{
		To: []string{"to@example.com"}, ReplyTo: []string{"bad\r\nBcc: x@example.com"}, Subject: "Hi", BodyPlain: "hello",
	})
	assert.Error(t, err, "a Reply-To containing a header injection must be rejected")
}

func TestSMTPProvider_BuildMessageAddresses(t *testing.T) {
	t.Parallel()

	provider := &SMTPProvider{fromEmail: "noreply@example.com"}
	override := "sales@example.com"

	message, err := provider.buildMessage(&email_dto.SendParams{
		From:      &override,
		To:        []string{"to@example.com"},
		Cc:        []string{"cc@example.com"},
		Bcc:       []string{"bcc@example.com"},
		Subject:   "Hi",
		BodyPlain: "hello",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"<sales@example.com>"}, message.GetFromString())
	assert.Equal(t, []string{"<to@example.com>"}, message.GetToString())
	assert.Equal(t, []string{"<cc@example.com>"}, message.GetCcString())
	assert.Equal(t, []string{"<bcc@example.com>"}, message.GetBccString())
	assert.Empty(t, message.GetAddrHeaderString(mail.HeaderReplyTo))
}

func TestSMTPProvider_BuildMessageEmptyFromOverrideUsesDefault(t *testing.T) {
	t.Parallel()

	provider := &SMTPProvider{fromEmail: "noreply@example.com"}
	empty := ""

	message, err := provider.buildMessage(&email_dto.SendParams{
		From: &empty, To: []string{"to@example.com"}, Subject: "Hi", BodyPlain: "hello",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"<noreply@example.com>"}, message.GetFromString())
}

func TestSMTPProvider_BuildMessageRejectsInvalidAddresses(t *testing.T) {
	t.Parallel()

	invalid := "not an address"
	testCases := map[string]struct {
		fromAddress string
		contains    string
		params      email_dto.SendParams
	}{
		"from":     {fromAddress: invalid, params: email_dto.SendParams{To: []string{"to@example.com"}}, contains: "From"},
		"to":       {params: email_dto.SendParams{To: []string{invalid}}, contains: "To"},
		"cc":       {params: email_dto.SendParams{To: []string{"to@example.com"}, Cc: []string{invalid}}, contains: "Cc"},
		"bcc":      {params: email_dto.SendParams{To: []string{"to@example.com"}, Bcc: []string{invalid}}, contains: "Bcc"},
		"reply-to": {params: email_dto.SendParams{To: []string{"to@example.com"}, ReplyTo: []string{invalid}}, contains: "Reply-To"},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			from := "noreply@example.com"
			if tc.fromAddress != "" {
				from = tc.fromAddress
			}
			provider := &SMTPProvider{fromEmail: from}
			params := tc.params
			params.Subject = "Hi"
			params.BodyPlain = "hello"

			_, err := provider.buildMessage(&params)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.contains)
		})
	}
}

func TestSMTPProvider_BuildMessageBodies(t *testing.T) {
	t.Parallel()

	provider := &SMTPProvider{fromEmail: "noreply@example.com"}
	testCases := map[string]struct {
		params    email_dto.SendParams
		wantParts []string
		absent    []string
	}{
		"plain only": {
			params:    email_dto.SendParams{BodyPlain: "plain body"},
			wantParts: []string{"Content-Type: text/plain", "plain body"},
			absent:    []string{"text/html"},
		},
		"html only": {
			params:    email_dto.SendParams{BodyHTML: "<p>html body</p>"},
			wantParts: []string{"Content-Type: text/html", "<p>html body</p>"},
			absent:    []string{"text/plain"},
		},
		"both": {
			params:    email_dto.SendParams{BodyPlain: "plain body", BodyHTML: "<p>html body</p>"},
			wantParts: []string{"multipart/alternative", "text/plain", "plain body", "text/html", "<p>html body</p>"},
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			params := tc.params
			params.To = []string{"to@example.com"}
			params.Subject = "Hi"

			message, err := provider.buildMessage(&params)
			require.NoError(t, err)
			raw := renderMessage(t, message)
			for _, want := range tc.wantParts {
				assert.Contains(t, raw, want)
			}
			for _, unwanted := range tc.absent {
				assert.NotContains(t, raw, unwanted)
			}
		})
	}
}

func TestSMTPProvider_BuildMessageAttachments(t *testing.T) {
	t.Parallel()

	provider := &SMTPProvider{fromEmail: "noreply@example.com"}

	message, err := provider.buildMessage(&email_dto.SendParams{
		To:       []string{"to@example.com"},
		Subject:  "Hi",
		BodyHTML: `<img src="cid:logo">`,
		Attachments: []email_dto.Attachment{
			{Filename: "logo.png", MIMEType: "image/png", ContentID: "logo", Content: []byte("png-bytes")},
			{Filename: "notes.txt", MIMEType: "text/plain", Content: []byte("notes")},
		},
	})
	require.NoError(t, err)

	require.Len(t, message.GetEmbeds(), 1)
	assert.Equal(t, "logo.png", message.GetEmbeds()[0].Name)
	require.Len(t, message.GetAttachments(), 1)
	assert.Equal(t, "notes.txt", message.GetAttachments()[0].Name)

	raw := renderMessage(t, message)
	assert.Contains(t, raw, `filename="logo.png"`)
	assert.Contains(t, raw, `filename="notes.txt"`)
}

func TestSMTPProvider_BuildMessageInlineImageContentIDIsBracketed(t *testing.T) {
	t.Parallel()

	provider := &SMTPProvider{fromEmail: "noreply@example.com"}

	message, err := provider.buildMessage(&email_dto.SendParams{
		To:       []string{"to@example.com"},
		Subject:  "Hi",
		BodyHTML: `<img src="cid:logo">`,
		Attachments: []email_dto.Attachment{
			{Filename: "logo.png", MIMEType: "image/png", ContentID: "logo", Content: []byte("png-bytes")},
		},
	})
	require.NoError(t, err)
	assert.Contains(t, renderMessage(t, message), "Content-Id: <logo>")
}

func TestSMTPProvider_SendDeliversOverStartTLSWithAuth(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{})
	provider := newFakeServerProvider(t, server)

	err := provider.Send(t.Context(), &email_dto.SendParams{
		To:        []string{"to@example.com"},
		Cc:        []string{"cc@example.com"},
		Bcc:       []string{"bcc@example.com"},
		ReplyTo:   []string{"visitor@example.org"},
		Subject:   "Contact enquiry",
		BodyPlain: "Hello from the test",
	})
	require.NoError(t, err)

	messages := server.messages()
	require.Len(t, messages, 1)
	received := messages[0]
	assert.True(t, received.tls, "message must be sent after STARTTLS")
	assert.Equal(t, "\x00smtp-user\x00smtp-pass", received.auth)
	assert.Equal(t, "noreply@example.com", received.from)
	assert.ElementsMatch(t, []string{"to@example.com", "cc@example.com", "bcc@example.com"}, received.recipients)
	assert.Contains(t, received.data, "Subject: Contact enquiry")
	assert.Contains(t, received.data, "Reply-To: <visitor@example.org>")
	assert.Contains(t, received.data, "Hello from the test")
	assert.NotContains(t, received.data, "bcc@example.com", "Bcc must not appear in the delivered headers")
}

func TestSMTPProvider_SendReusesConnection(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{})
	provider := newFakeServerProvider(t, server)

	for range 3 {
		require.NoError(t, provider.Send(t.Context(), plainEmail()))
	}

	assert.Len(t, server.messages(), 3)
	assert.Equal(t, 1, server.connectionCount(), "sends must share one persistent connection")
	assert.GreaterOrEqual(t, server.resetCount(), 2, "a cached client is checked with RSET before reuse")
}

func TestSMTPProvider_SendReconnectsAfterConnectionLoss(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{})
	provider := newFakeServerProvider(t, server)

	require.NoError(t, provider.Send(t.Context(), plainEmail()))
	server.dropConnections()

	require.NoError(t, provider.Send(t.Context(), plainEmail()))
	assert.Len(t, server.messages(), 2)
	assert.Equal(t, 2, server.connectionCount(), "a dead cached connection must be replaced")
}

func TestSMTPProvider_SendConnectionRefused(t *testing.T) {
	t.Parallel()

	provider, err := NewSMTPProvider(t.Context(), SMTPProviderArgs{
		Host: "127.0.0.1", Port: closedPort(t), Username: "u", Password: "p", FromEmail: "noreply@example.com",
	})
	require.NoError(t, err)

	err = provider.Send(t.Context(), plainEmail())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get or create SMTP client")
	assert.Nil(t, provider.client, "a failed dial must not leave a cached client")
}

func TestSMTPProvider_SendInvalidParamsDoesNotConnect(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{})
	provider := newFakeServerProvider(t, server)

	err := provider.Send(t.Context(), &email_dto.SendParams{Subject: "Hi", BodyPlain: "no recipients"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to build mail message")
	assert.Zero(t, server.connectionCount())
}

func TestSMTPProvider_SendRequiresStartTLS(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{noStartTLS: true})
	provider := newFakeServerProvider(t, server)

	err := provider.Send(t.Context(), plainEmail())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "STARTTLS")
	assert.Empty(t, server.messages())
}

func TestSMTPProvider_SendRejectedRecipient(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{rejectRecipient: "blocked@example.com"})
	provider := newFakeServerProvider(t, server)

	err := provider.Send(t.Context(), &email_dto.SendParams{
		To: []string{"blocked@example.com"}, Subject: "Hi", BodyPlain: "hello",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to send email over persistent connection")
	assert.Empty(t, server.messages())
}

func TestSMTPProvider_SendCancelledContext(t *testing.T) {
	t.Parallel()

	provider, err := NewSMTPProvider(t.Context(), SMTPProviderArgs{
		Host: "127.0.0.1", Port: closedPort(t), FromEmail: "noreply@example.com",
	}, email_domain.WithRateLimit(0.001, 1))
	require.NoError(t, err)

	require.Error(t, provider.Send(t.Context(), plainEmail()), "first send uses the only burst token and fails to dial")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = provider.Send(ctx, plainEmail())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rate limiter wait failed")
}

func TestSMTPProvider_SendWithoutCredentialsToOpenRelay(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{noAuth: true})
	provider, err := NewSMTPProvider(t.Context(), SMTPProviderArgs{
		Host: "127.0.0.1", Port: server.port, FromEmail: "noreply@example.com", TLSConfig: server.clientTLSConfig(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = provider.Close(context.WithoutCancel(t.Context())) })

	require.NoError(t, provider.Send(t.Context(), plainEmail()))
	assert.Len(t, server.messages(), 1)
}

func TestSMTPProvider_SendBulkCollectsFailures(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{})
	provider := newFakeServerProvider(t, server)

	invalid := &email_dto.SendParams{Subject: "Broken", BodyPlain: "no recipients"}
	err := provider.SendBulk(t.Context(), []*email_dto.SendParams{plainEmail(), invalid, plainEmail()})
	require.Error(t, err)

	var multiError *email_domain.MultiError
	require.ErrorAs(t, err, &multiError)
	require.Len(t, multiError.Errors, 1)
	assert.Equal(t, "Broken", multiError.Errors[0].Email.Subject)
	assert.Equal(t, 1, multiError.Errors[0].Attempt)
	assert.Len(t, server.messages(), 2, "the valid emails are still delivered")
}

func TestSMTPProvider_SendBulkAllSucceed(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{})
	provider := newFakeServerProvider(t, server)

	require.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{plainEmail(), plainEmail()}))
	assert.Len(t, server.messages(), 2)
	assert.Equal(t, 1, server.connectionCount())
}

func TestSMTPProvider_CheckReadinessAfterConnect(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{})
	provider := newFakeServerProvider(t, server)
	require.NoError(t, provider.Send(t.Context(), plainEmail()))

	status := provider.Check(t.Context(), healthprobe_dto.CheckTypeReadiness)
	assert.Equal(t, healthprobe_dto.StateHealthy, status.State)
	assert.Contains(t, status.Message, "connected")
}

func TestSMTPProvider_CloseQuitsConnection(t *testing.T) {
	t.Parallel()

	server := startFakeSMTPServer(t, fakeSMTPConfig{})
	provider := newFakeServerProvider(t, server)
	require.NoError(t, provider.Send(t.Context(), plainEmail()))

	require.NoError(t, provider.Close(t.Context()))
	assert.Nil(t, provider.client)
	assert.Eventually(t, func() bool { return server.quitCount() == 1 }, 2*time.Second, 10*time.Millisecond)

	require.NoError(t, provider.Close(t.Context()), "closing twice is a no-op")
}

func plainEmail() *email_dto.SendParams {
	return &email_dto.SendParams{To: []string{"to@example.com"}, Subject: "Hi", BodyPlain: "hello"}
}

func renderMessage(t *testing.T, message *mail.Msg) string {
	t.Helper()

	var builder strings.Builder
	_, err := message.WriteTo(&builder)
	require.NoError(t, err)
	return builder.String()
}

func closedPort(t *testing.T) int {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())
	return port
}

func newFakeServerProvider(t *testing.T, server *fakeSMTPServer) *SMTPProvider {
	t.Helper()

	provider, err := NewSMTPProvider(t.Context(), SMTPProviderArgs{
		Host:      "127.0.0.1",
		Port:      server.port,
		Username:  "smtp-user",
		Password:  "smtp-pass",
		FromEmail: "noreply@example.com",
		TLSConfig: server.clientTLSConfig(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = provider.Close(context.WithoutCancel(t.Context())) })
	return provider
}

type fakeSMTPConfig struct {
	rejectRecipient string
	noStartTLS      bool
	noAuth          bool
}

type receivedMessage struct {
	from       string
	auth       string
	data       string
	recipients []string
	tls        bool
}

type fakeSMTPServer struct {
	listener    net.Listener
	tlsConfig   *tls.Config
	roots       *x509.CertPool
	connections map[net.Conn]struct{}
	received    []receivedMessage
	config      fakeSMTPConfig
	wg          sync.WaitGroup
	port        int
	accepted    int
	resets      int
	quits       int
	mu          sync.Mutex
}

func startFakeSMTPServer(t *testing.T, config fakeSMTPConfig) *fakeSMTPServer {
	t.Helper()

	certificate, roots := newLocalhostCertificate(t)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	server := &fakeSMTPServer{
		listener:    listener,
		tlsConfig:   &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12},
		connections: make(map[net.Conn]struct{}),
		config:      config,
		port:        listener.Addr().(*net.TCPAddr).Port,
		roots:       roots,
	}
	ctx := t.Context()
	server.wg.Go(func() { server.acceptLoop(ctx) })
	t.Cleanup(server.stop)
	return server
}

func (s *fakeSMTPServer) acceptLoop(ctx context.Context) {
	for {
		connection, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.accepted++
		s.connections[connection] = struct{}{}
		s.mu.Unlock()
		s.wg.Go(func() { s.serve(ctx, connection) })
	}
}

func (s *fakeSMTPServer) clientTLSConfig() *tls.Config {
	return &tls.Config{RootCAs: s.roots, MinVersion: tls.VersionTLS12}
}

func (s *fakeSMTPServer) stop() {
	_ = s.listener.Close()
	s.dropConnections()
	s.wg.Wait()
}

func (s *fakeSMTPServer) dropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for connection := range s.connections {
		_ = connection.Close()
	}
}

func (s *fakeSMTPServer) messages() []receivedMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]receivedMessage(nil), s.received...)
}

func (s *fakeSMTPServer) connectionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted
}

func (s *fakeSMTPServer) resetCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resets
}

func (s *fakeSMTPServer) quitCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.quits
}

type fakeSMTPSession struct {
	connection net.Conn
	reader     *bufio.Reader
	authed     string
	current    receivedMessage
	isTLS      bool
}

func (s *fakeSMTPServer) serve(ctx context.Context, connection net.Conn) {
	defer func() {
		_ = connection.Close()
		s.mu.Lock()
		delete(s.connections, connection)
		s.mu.Unlock()
	}()

	session := &fakeSMTPSession{connection: connection, reader: bufio.NewReader(connection)}
	session.reply("220 localhost ESMTP fake")
	for {
		line, err := session.reader.ReadString('\n')
		if err != nil {
			return
		}
		if !s.handle(ctx, session, strings.TrimRight(line, "\r\n")) {
			return
		}
	}
}

func (s *fakeSMTPServer) handle(ctx context.Context, session *fakeSMTPSession, line string) bool {
	verb, argument, _ := strings.Cut(line, " ")
	switch strings.ToUpper(verb) {
	case "EHLO", "HELO":
		session.reply(s.ehloReply(session.isTLS))
	case "STARTTLS":
		return s.startTLS(ctx, session)
	case "AUTH":
		return s.auth(session, argument)
	case "MAIL":
		session.current = receivedMessage{from: angleAddress(argument), auth: session.authed, tls: session.isTLS}
		session.reply("250 OK")
	case "RCPT":
		s.recipient(session, angleAddress(argument))
	case "DATA":
		return s.data(session)
	case "RSET":
		s.mu.Lock()
		s.resets++
		s.mu.Unlock()
		session.current = receivedMessage{}
		session.reply("250 OK")
	case "NOOP":
		session.reply("250 OK")
	case "QUIT":
		s.mu.Lock()
		s.quits++
		s.mu.Unlock()
		session.reply("221 Bye")
		return false
	default:
		session.reply("502 Command not implemented")
	}
	return true
}

func (s *fakeSMTPServer) ehloReply(isTLS bool) string {
	lines := []string{"localhost"}
	if !isTLS && !s.config.noStartTLS {
		lines = append(lines, "STARTTLS")
	}
	if !s.config.noAuth {
		lines = append(lines, "AUTH PLAIN LOGIN")
	}
	var builder strings.Builder
	for i, line := range lines {
		separator := "-"
		if i == len(lines)-1 {
			separator = " "
		}
		builder.WriteString("250" + separator + line)
		if i < len(lines)-1 {
			builder.WriteString("\r\n")
		}
	}
	return builder.String()
}

func (s *fakeSMTPServer) startTLS(ctx context.Context, session *fakeSMTPSession) bool {
	session.reply("220 Ready to start TLS")
	tlsConnection := tls.Server(session.connection, s.tlsConfig)
	handshakeCtx, cancel := context.WithTimeoutCause(ctx, 5*time.Second, errTestTimeout)
	defer cancel()
	if err := tlsConnection.HandshakeContext(handshakeCtx); err != nil {
		return false
	}
	s.mu.Lock()
	delete(s.connections, session.connection)
	s.connections[tlsConnection] = struct{}{}
	s.mu.Unlock()
	session.connection = tlsConnection
	session.reader = bufio.NewReader(tlsConnection)
	session.isTLS = true
	return true
}

func (*fakeSMTPServer) auth(session *fakeSMTPSession, argument string) bool {
	mechanism, initial, _ := strings.Cut(argument, " ")
	if !strings.EqualFold(mechanism, "PLAIN") {
		session.reply("504 Unrecognised authentication type")
		return true
	}
	if initial == "" {
		session.reply("334 ")
		line, err := session.reader.ReadString('\n')
		if err != nil {
			return false
		}
		initial = strings.TrimRight(line, "\r\n")
	}
	decoded, err := base64.StdEncoding.DecodeString(initial)
	if err != nil {
		session.reply("501 Invalid base64")
		return true
	}
	session.authed = string(decoded)
	session.reply("235 Authentication successful")
	return true
}

func (s *fakeSMTPServer) recipient(session *fakeSMTPSession, address string) {
	if s.config.rejectRecipient != "" && address == s.config.rejectRecipient {
		session.reply("550 Mailbox unavailable")
		return
	}
	session.current.recipients = append(session.current.recipients, address)
	session.reply("250 OK")
}

func (s *fakeSMTPServer) data(session *fakeSMTPSession) bool {
	session.reply("354 End data with <CR><LF>.<CR><LF>")
	var body strings.Builder
	for {
		line, err := session.reader.ReadString('\n')
		if err != nil {
			return false
		}
		if line == ".\r\n" {
			break
		}
		body.WriteString(line)
	}
	session.current.data = body.String()
	s.mu.Lock()
	s.received = append(s.received, session.current)
	s.mu.Unlock()
	session.current = receivedMessage{}
	session.reply("250 OK: queued")
	return true
}

func (session *fakeSMTPSession) reply(line string) {
	_ = session.connection.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, _ = session.connection.Write([]byte(line + "\r\n"))
}

func angleAddress(argument string) string {
	start := strings.IndexByte(argument, '<')
	end := strings.IndexByte(argument, '>')
	if start < 0 || end <= start {
		return ""
	}
	return argument[start+1 : end]
}

func newLocalhostCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(now.UnixNano()),
		Subject:               pkix.Name{CommonName: "piko smtp test"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost"},
	}
	certificateDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(certificateDER)
	require.NoError(t, err)

	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{certificateDER}, PrivateKey: key, Leaf: leaf}, roots
}

func TestNewSMTPProvider_RejectsPasswordWithoutUsername(t *testing.T) {
	t.Parallel()

	provider, err := NewSMTPProvider(t.Context(), SMTPProviderArgs{
		Host: "127.0.0.1", Port: 25, Password: "secret", FromEmail: "noreply@example.com",
	})
	require.ErrorIs(t, err, errPasswordWithoutUsername)
	assert.Nil(t, provider)
}

func TestNewSMTPProvider_ClonesTLSConfig(t *testing.T) {
	t.Parallel()

	callerConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	provider, err := NewSMTPProvider(t.Context(), SMTPProviderArgs{
		Host: "mail.example.com", Port: 587, FromEmail: "noreply@example.com", TLSConfig: callerConfig,
	})
	require.NoError(t, err)
	require.NotNil(t, provider.tlsConfig)
	assert.NotSame(t, callerConfig, provider.tlsConfig)
	assert.Equal(t, "mail.example.com", provider.tlsConfig.ServerName)
	assert.Empty(t, callerConfig.ServerName)

	callerConfig.MinVersion = tls.VersionTLS13
	assert.Equal(t, uint16(tls.VersionTLS12), provider.tlsConfig.MinVersion)

	explicit, err := NewSMTPProvider(t.Context(), SMTPProviderArgs{
		Host: "127.0.0.1", Port: 587, FromEmail: "noreply@example.com",
		TLSConfig: &tls.Config{ServerName: "relay.internal", MinVersion: tls.VersionTLS12},
	})
	require.NoError(t, err)
	assert.Equal(t, "relay.internal", explicit.tlsConfig.ServerName)

	withoutConfig, err := NewSMTPProvider(t.Context(), SMTPProviderArgs{Host: "127.0.0.1", Port: 587, FromEmail: "noreply@example.com"})
	require.NoError(t, err)
	assert.Nil(t, withoutConfig.tlsConfig)
}

func TestSMTPProvider_BuildMessageRejectsInvalidContentID(t *testing.T) {
	t.Parallel()

	provider := &SMTPProvider{fromEmail: "noreply@example.com"}

	_, err := provider.buildMessage(&email_dto.SendParams{
		To: []string{"to@example.com"}, Subject: "Hi", BodyHTML: `<img src="cid:logo">`,
		Attachments: []email_dto.Attachment{
			{Filename: "logo.png", MIMEType: "image/png", ContentID: "logo\r\nBcc: evil@example.com", Content: []byte("png")},
		},
	})
	require.ErrorIs(t, err, email_domain.ErrInvalidContentID)
}
