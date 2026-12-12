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

package email_provider_mailgun

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailgun/mailgun-go/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/email/email_dto"
)

var (
	errTestTimeout = errors.New("test timeout elapsed")
)

func TestAddRecipients_ReplyTo(t *testing.T) {
	t.Parallel()

	message := mailgun.NewMessage("example.com", "from@example.com", "S", "B", "to@example.com")
	addRecipients(message, &email_dto.SendParams{ReplyTo: []string{"a@example.org", "b@example.org"}})
	assert.Equal(t, "a@example.org, b@example.org", message.Headers()["Reply-To"])

	plain := mailgun.NewMessage("example.com", "from@example.com", "S", "B", "to@example.com")
	addRecipients(plain, &email_dto.SendParams{})
	_, set := plain.Headers()["Reply-To"]
	assert.False(t, set)
}

const (
	testDomain    = "mg.example.com"
	testAPIKey    = "test-api-key"
	testFrom      = "noreply@example.com"
	failRecipient = "fail@example.org"
)

type capturedRequest struct {
	form     map[string][]string
	files    map[string][]string
	contents map[string]string
	method   string
	path     string
	username string
	password string
}

type fakeMailgun struct {
	server   *httptest.Server
	requests []capturedRequest
	mu       sync.Mutex
}

func newFakeMailgun(t *testing.T) *fakeMailgun {
	t.Helper()

	fake := &fakeMailgun{}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured := capturedRequest{
			method:   r.Method,
			path:     r.URL.Path,
			form:     map[string][]string{},
			files:    map[string][]string{},
			contents: map[string]string{},
		}
		captured.username, captured.password, _ = r.BasicAuth()

		if err := r.ParseMultipartForm(1 << 20); err == nil {
			maps.Copy(captured.form, r.MultipartForm.Value)
			for field, headers := range r.MultipartForm.File {
				for _, header := range headers {
					captured.files[field] = append(captured.files[field], header.Filename)
					file, openErr := header.Open()
					if openErr == nil {
						content, _ := io.ReadAll(file)
						_ = file.Close()
						captured.contents[header.Filename] = string(content)
					}
				}
			}
		} else if err := r.ParseForm(); err == nil {
			maps.Copy(captured.form, r.PostForm)
		}

		fake.mu.Lock()
		fake.requests = append(fake.requests, captured)
		fake.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		for _, to := range captured.form["to"] {
			if strings.Contains(to, failRecipient) {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "rejected recipient"})
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "<test-id@example.com>", "message": "Queued. Thank you."})
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeMailgun) captured() []capturedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]capturedRequest(nil), f.requests...)
}

func newTestProvider(t *testing.T, fake *fakeMailgun, opts ...ProviderOption) *MailgunProvider {
	t.Helper()

	if len(opts) == 0 {
		opts = []ProviderOption{email_domain.WithUnlimitedRate()}
	}
	port, err := NewMailgunProvider(t.Context(), MailgunProviderArgs{
		Domain:    testDomain,
		APIKey:    testAPIKey,
		FromEmail: testFrom,
		APIBase:   fake.server.URL,
	}, opts...)
	require.NoError(t, err)
	provider, ok := port.(*MailgunProvider)
	require.True(t, ok)
	return provider
}

func newOfflineProvider() *MailgunProvider {
	return &MailgunProvider{fromEmail: testFrom, domain: testDomain}
}

func TestNewMailgunProvider_RequiredArguments(t *testing.T) {
	t.Parallel()

	valid := MailgunProviderArgs{Domain: testDomain, APIKey: testAPIKey, FromEmail: testFrom}
	testCases := []struct {
		name    string
		mutate  func(*MailgunProviderArgs)
		wantErr string
	}{
		{name: "missing domain", mutate: func(a *MailgunProviderArgs) { a.Domain = "" }, wantErr: "domain must not be empty"},
		{name: "missing API key", mutate: func(a *MailgunProviderArgs) { a.APIKey = "" }, wantErr: "API key must not be empty"},
		{name: "missing from email", mutate: func(a *MailgunProviderArgs) { a.FromEmail = "" }, wantErr: "from email must not be empty"},
		{name: "API base with version", mutate: func(a *MailgunProviderArgs) { a.APIBase = "https://api.example.com/v3" }, wantErr: "setting mailgun API base"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			arguments := valid
			tc.mutate(&arguments)
			provider, err := NewMailgunProvider(t.Context(), arguments)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
			assert.Nil(t, provider)
		})
	}
}

func TestNewMailgunProvider_Defaults(t *testing.T) {
	t.Parallel()

	port, err := NewMailgunProvider(t.Context(), MailgunProviderArgs{
		Domain: testDomain, APIKey: testAPIKey, FromEmail: testFrom,
	})
	require.NoError(t, err)
	provider, ok := port.(*MailgunProvider)
	require.True(t, ok)

	assert.Equal(t, testDomain, provider.domain)
	assert.Equal(t, testFrom, provider.fromEmail)
	assert.NotNil(t, provider.rateLimiter)
	assert.Equal(t, mailgun.APIBase, provider.client.APIBase(), "an empty APIBase keeps the default endpoint")
}

func TestMailgunProvider_SupportsBulkSendingAndClose(t *testing.T) {
	t.Parallel()

	provider := newOfflineProvider()
	assert.False(t, provider.SupportsBulkSending())
	assert.NoError(t, provider.Close(t.Context()))
}

func TestValidateSendParams(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		params  *email_dto.SendParams
		wantErr error
		name    string
	}{
		{name: "no recipients", params: &email_dto.SendParams{BodyPlain: "hi"}, wantErr: email_domain.ErrRecipientRequired},
		{name: "no body", params: &email_dto.SendParams{To: []string{"to@example.com"}}, wantErr: email_domain.ErrBodyRequired},
		{name: "plain body only", params: &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "hi"}},
		{name: "HTML body only", params: &email_dto.SendParams{To: []string{"to@example.com"}, BodyHTML: "<p>hi</p>"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateSendParams(tc.params)
			if tc.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			assert.ErrorIs(t, err, tc.wantErr)
		})
	}
}

func TestBuildMailgunMessage_DefaultSenderAndBodies(t *testing.T) {
	t.Parallel()

	message, err := newOfflineProvider().buildMailgunMessage(&email_dto.SendParams{
		To:        []string{"a@example.com", "b@example.com"},
		Cc:        []string{"cc@example.com"},
		Bcc:       []string{"bcc@example.com"},
		Subject:   "Greetings",
		BodyPlain: "hello",
		BodyHTML:  "<p>hello</p>",
	})
	require.NoError(t, err)

	assert.Equal(t, testDomain, message.Domain())
	assert.Equal(t, testFrom, message.From())
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, message.To())
	assert.Equal(t, []string{"cc@example.com"}, message.CC())
	assert.Equal(t, []string{"bcc@example.com"}, message.BCC())
	assert.Equal(t, "Greetings", message.Subject())
	assert.Equal(t, "hello", message.Text())
	assert.Equal(t, "<p>hello</p>", message.HTML())
}

func TestBuildMailgunMessage_FromOverrideAndNoHTML(t *testing.T) {
	t.Parallel()

	from := "override@example.org"
	message, err := newOfflineProvider().buildMailgunMessage(&email_dto.SendParams{
		From: &from, To: []string{"to@example.com"}, BodyPlain: "hello",
	})
	require.NoError(t, err)

	assert.Equal(t, from, message.From())
	assert.Empty(t, message.HTML(), "HTML is only set when a HTML body is given")
	assert.Empty(t, message.CC())
	assert.Empty(t, message.BCC())
}

func TestBuildMailgunMessage_Attachments(t *testing.T) {
	t.Parallel()

	message, err := newOfflineProvider().buildMailgunMessage(&email_dto.SendParams{
		To:       []string{"to@example.com"},
		BodyHTML: `<img src="cid:logo">`,
		Attachments: []email_dto.Attachment{
			{Filename: "notes.txt", MIMEType: "text/plain", Content: []byte("notes")},
			{Filename: "logo.png", MIMEType: "image/png", ContentID: "logo", Content: []byte("png")},
		},
	})
	require.NoError(t, err)

	buffers := message.BufferAttachments()
	require.Len(t, buffers, 1, "attachments without a ContentID are regular attachments")
	assert.Equal(t, "notes.txt", buffers[0].Filename)
	assert.Equal(t, []byte("notes"), buffers[0].Buffer)

	inlines := message.ReaderInlines()
	require.Len(t, inlines, 1, "attachments with a ContentID are inline")
	assert.Equal(t, "logo", inlines[0].Filename, "inline parts are named after the ContentID so cid: references resolve")
	content, err := io.ReadAll(inlines[0].ReadCloser)
	require.NoError(t, err)
	assert.Equal(t, []byte("png"), content)
}

func TestApplyProviderOptions(t *testing.T) {
	t.Parallel()

	t.Run("all options", func(t *testing.T) {
		t.Parallel()

		message := mailgun.NewMessage(testDomain, testFrom, "S", "B", "to@example.com")
		err := applyProviderOptions(message, map[string]any{
			optionKeyTag:              "welcome",
			optionKeyTracking:         true,
			optionKeyTrackingClicks:   false,
			optionKeyTrackingOpens:    true,
			optionKeyRequireTLS:       true,
			optionKeySkipVerification: true,
		})
		require.NoError(t, err)

		assert.Equal(t, []string{"welcome"}, message.Tags())
		require.NotNil(t, message.Tracking())
		assert.True(t, *message.Tracking())
		require.NotNil(t, message.TrackingClicks())
		assert.Equal(t, "no", *message.TrackingClicks())
		require.NotNil(t, message.TrackingOpens())
		assert.True(t, *message.TrackingOpens())
		assert.True(t, message.RequireTLS())
		assert.True(t, message.SkipVerification())
	})

	t.Run("nil options leave the message unchanged", func(t *testing.T) {
		t.Parallel()

		message := mailgun.NewMessage(testDomain, testFrom, "S", "B", "to@example.com")
		require.NoError(t, applyProviderOptions(message, nil))

		assert.Empty(t, message.Tags())
		assert.Nil(t, message.Tracking())
		assert.Nil(t, message.TrackingClicks())
		assert.Nil(t, message.TrackingOpens())
		assert.False(t, message.RequireTLS())
		assert.False(t, message.SkipVerification())
	})

	t.Run("wrongly typed options are ignored", func(t *testing.T) {
		t.Parallel()

		message := mailgun.NewMessage(testDomain, testFrom, "S", "B", "to@example.com")
		err := applyProviderOptions(message, map[string]any{
			optionKeyTag:        42,
			optionKeyTracking:   "yes",
			optionKeyRequireTLS: 1,
		})
		require.NoError(t, err)

		assert.Empty(t, message.Tags())
		assert.Nil(t, message.Tracking())
		assert.False(t, message.RequireTLS())
	})
}

func TestMailgunProvider_SendPostsMessage(t *testing.T) {
	t.Parallel()

	fake := newFakeMailgun(t)
	provider := newTestProvider(t, fake)

	err := provider.Send(t.Context(), &email_dto.SendParams{
		To:              []string{"to@example.com"},
		Cc:              []string{"cc@example.com"},
		Bcc:             []string{"bcc@example.com"},
		ReplyTo:         []string{"visitor@example.org"},
		Subject:         "Greetings",
		BodyPlain:       "hello",
		BodyHTML:        "<p>hello</p>",
		ProviderOptions: map[string]any{optionKeyTag: "welcome"},
		Attachments: []email_dto.Attachment{
			{Filename: "notes.txt", MIMEType: "text/plain", Content: []byte("notes")},
		},
	})
	require.NoError(t, err)

	requests := fake.captured()
	require.Len(t, requests, 1)
	request := requests[0]

	assert.Equal(t, http.MethodPost, request.method)
	assert.Equal(t, "/v3/"+testDomain+"/messages", request.path)
	assert.Equal(t, "api", request.username)
	assert.Equal(t, testAPIKey, request.password)
	assert.Equal(t, []string{testFrom}, request.form["from"])
	assert.Equal(t, []string{"to@example.com"}, request.form["to"])
	assert.Equal(t, []string{"cc@example.com"}, request.form["cc"])
	assert.Equal(t, []string{"bcc@example.com"}, request.form["bcc"])
	assert.Equal(t, []string{"visitor@example.org"}, request.form["h:Reply-To"])
	assert.Equal(t, []string{"Greetings"}, request.form["subject"])
	assert.Equal(t, []string{"hello"}, request.form["text"])
	assert.Equal(t, []string{"<p>hello</p>"}, request.form["html"])
	assert.Equal(t, []string{"welcome"}, request.form["o:tag"])
	assert.Equal(t, []string{"notes.txt"}, request.files["attachment"])
	assert.Equal(t, "notes", request.contents["notes.txt"])
}

func TestMailgunProvider_SendValidationFailsBeforeRequest(t *testing.T) {
	t.Parallel()

	fake := newFakeMailgun(t)
	provider := newTestProvider(t, fake)

	err := provider.Send(t.Context(), &email_dto.SendParams{BodyPlain: "hello"})
	assert.ErrorIs(t, err, email_domain.ErrRecipientRequired)

	err = provider.Send(t.Context(), &email_dto.SendParams{To: []string{"to@example.com"}})
	assert.ErrorIs(t, err, email_domain.ErrBodyRequired)

	assert.Empty(t, fake.captured(), "invalid emails must not reach Mailgun")
}

func TestMailgunProvider_SendReturnsAPIError(t *testing.T) {
	t.Parallel()

	fake := newFakeMailgun(t)
	provider := newTestProvider(t, fake)

	err := provider.Send(t.Context(), &email_dto.SendParams{
		To: []string{failRecipient}, Subject: "S", BodyPlain: "hello",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to send email via Mailgun")
	assert.Len(t, fake.captured(), 1)
}

func TestMailgunProvider_SendRespectsRateLimiter(t *testing.T) {
	t.Parallel()

	fake := newFakeMailgun(t)
	provider := newTestProvider(t, fake, email_domain.WithRateLimit(0.001, 1))
	params := &email_dto.SendParams{To: []string{"to@example.com"}, Subject: "S", BodyPlain: "hello"}

	require.NoError(t, provider.Send(t.Context(), params), "the first send uses the burst token")

	ctx, cancel := context.WithTimeoutCause(t.Context(), 50*time.Millisecond, errTestTimeout)
	defer cancel()
	err := provider.Send(ctx, params)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rate limiter wait failed")
	assert.Len(t, fake.captured(), 1, "a rate-limited send must not reach Mailgun")
}

func TestMailgunProvider_SendBulkEmpty(t *testing.T) {
	t.Parallel()

	fake := newFakeMailgun(t)
	provider := newTestProvider(t, fake)

	assert.NoError(t, provider.SendBulk(t.Context(), nil))
	assert.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{}))
	assert.Empty(t, fake.captured())
}

func TestMailgunProvider_SendBulkSendsEachEmail(t *testing.T) {
	t.Parallel()

	fake := newFakeMailgun(t)
	provider := newTestProvider(t, fake)

	err := provider.SendBulk(t.Context(), []*email_dto.SendParams{
		{To: []string{"one@example.com"}, Subject: "First", BodyPlain: "1"},
		{To: []string{"two@example.com"}, Subject: "Second", BodyPlain: "2"},
	})
	require.NoError(t, err)

	requests := fake.captured()
	require.Len(t, requests, 2)
	assert.Equal(t, []string{"one@example.com"}, requests[0].form["to"])
	assert.Equal(t, []string{"First"}, requests[0].form["subject"])
	assert.Equal(t, []string{"two@example.com"}, requests[1].form["to"])
	assert.Equal(t, []string{"Second"}, requests[1].form["subject"])
}

func TestMailgunProvider_SendBulkPartialFailure(t *testing.T) {
	t.Parallel()

	fake := newFakeMailgun(t)
	provider := newTestProvider(t, fake)

	rejected := &email_dto.SendParams{To: []string{failRecipient}, Subject: "Rejected", BodyPlain: "2"}
	invalid := &email_dto.SendParams{Subject: "No recipient", BodyPlain: "3"}
	err := provider.SendBulk(t.Context(), []*email_dto.SendParams{
		{To: []string{"ok@example.com"}, Subject: "Accepted", BodyPlain: "1"},
		rejected,
		invalid,
		{To: []string{"ok2@example.com"}, Subject: "Also accepted", BodyPlain: "4"},
	})
	require.Error(t, err)

	var multiError *email_domain.MultiError
	require.True(t, errors.As(err, &multiError), "bulk failures are reported as a MultiError")
	require.Len(t, multiError.Errors, 2, "only the failed emails are reported")

	assert.Equal(t, "Rejected", multiError.Errors[0].Email.Subject)
	assert.Contains(t, multiError.Errors[0].Error.Error(), "failed to send email via Mailgun")
	assert.Equal(t, 1, multiError.Errors[0].Attempt)
	assert.False(t, multiError.Errors[0].FirstAttempt.IsZero())

	assert.Equal(t, "No recipient", multiError.Errors[1].Email.Subject)
	assert.ErrorIs(t, multiError.Errors[1].Error, email_domain.ErrRecipientRequired)

	assert.Len(t, fake.captured(), 3, "the remaining emails are still sent after a failure")
}
