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

package email_provider_postmark

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mrz1836/postmark"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/email/email_dto"
)

func TestBuildPostmarkMessage_ReplyTo(t *testing.T) {
	t.Parallel()

	provider := &PostmarkProvider{fromEmail: "hello@example.com"}

	single := provider.buildPostmarkMessage(&email_dto.SendParams{
		To: []string{"team@example.com"}, ReplyTo: []string{"visitor@example.org"},
	})
	assert.Equal(t, "visitor@example.org", single.ReplyTo)
	assert.Equal(t, "hello@example.com", single.From)

	multiple := provider.buildPostmarkMessage(&email_dto.SendParams{
		To: []string{"team@example.com"}, ReplyTo: []string{"a@example.org", "b@example.org"},
	})
	assert.Equal(t, "a@example.org,b@example.org", multiple.ReplyTo)

	none := provider.buildPostmarkMessage(&email_dto.SendParams{To: []string{"team@example.com"}})
	assert.Empty(t, none.ReplyTo)
}

type fakePostmark struct {
	respond  func(message postmark.Email) (int, string)
	requests []fakePostmarkRequest
	mu       sync.Mutex
}

type fakePostmarkRequest struct {
	header  http.Header
	path    string
	message postmark.Email
}

func (f *fakePostmark) sent() []fakePostmarkRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakePostmarkRequest(nil), f.requests...)
}

func newTestPostmarkProvider(t *testing.T, respond func(message postmark.Email) (int, string)) (*PostmarkProvider, *fakePostmark) {
	t.Helper()

	fake := &fakePostmark{respond: respond}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var message postmark.Email
		if err := json.Unmarshal(body, &message); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		fake.mu.Lock()
		fake.requests = append(fake.requests, fakePostmarkRequest{header: r.Header.Clone(), message: message, path: r.URL.Path})
		fake.mu.Unlock()

		status, responseBody := http.StatusOK, `{"MessageID":"msg-1","ErrorCode":0,"Message":"OK"}`
		if fake.respond != nil {
			status, responseBody = fake.respond(message)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, responseBody)
	}))
	t.Cleanup(server.Close)

	port, err := NewPostmarkProvider(t.Context(), PostmarkProviderArgs{
		ServerToken:  "server-token",
		AccountToken: "account-token",
		FromEmail:    "sender@example.com",
	}, email_domain.WithRateLimit(0, 0))
	require.NoError(t, err)
	provider, ok := port.(*PostmarkProvider)
	require.True(t, ok)
	provider.client.BaseURL = server.URL
	return provider, fake
}

func validParams(to ...string) *email_dto.SendParams {
	if len(to) == 0 {
		to = []string{"to@example.com"}
	}
	return &email_dto.SendParams{To: to, Subject: "Subject", BodyPlain: "plain body"}
}

func TestNewPostmarkProvider(t *testing.T) {
	t.Parallel()

	t.Run("valid arguments", func(t *testing.T) {
		t.Parallel()

		port, err := NewPostmarkProvider(t.Context(), PostmarkProviderArgs{
			ServerToken: "server-token", AccountToken: "account-token", FromEmail: "sender@example.com",
		})
		require.NoError(t, err)
		provider, ok := port.(*PostmarkProvider)
		require.True(t, ok)
		assert.Equal(t, "sender@example.com", provider.fromEmail)
		assert.Equal(t, "server-token", provider.serverToken)
		assert.Equal(t, "account-token", provider.accountToken)
		assert.Equal(t, "server-token", provider.client.ServerToken)
		assert.Equal(t, "account-token", provider.client.AccountToken)
		assert.NotNil(t, provider.rateLimiter, "the default rate limit applies when no option is given")
	})

	t.Run("rate limit disabled by option", func(t *testing.T) {
		t.Parallel()

		port, err := NewPostmarkProvider(t.Context(), PostmarkProviderArgs{
			ServerToken: "server-token", FromEmail: "sender@example.com",
		}, email_domain.WithRateLimit(0, 0))
		require.NoError(t, err)
		provider, ok := port.(*PostmarkProvider)
		require.True(t, ok)
		assert.Nil(t, provider.rateLimiter)
	})

	errorCases := []struct {
		name    string
		args    PostmarkProviderArgs
		wantErr string
	}{
		{name: "empty server token", args: PostmarkProviderArgs{FromEmail: "sender@example.com"}, wantErr: "server token"},
		{name: "empty from email", args: PostmarkProviderArgs{ServerToken: "server-token"}, wantErr: "from email"},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			port, err := NewPostmarkProvider(t.Context(), tc.args)
			require.Error(t, err)
			assert.Nil(t, port)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestBuildPostmarkMessage(t *testing.T) {
	t.Parallel()

	provider := &PostmarkProvider{fromEmail: "default@example.com"}
	override := "override@example.com"

	t.Run("default sender and plain fields", func(t *testing.T) {
		t.Parallel()

		message := provider.buildPostmarkMessage(&email_dto.SendParams{
			To:        []string{"a@example.com", "b@example.com"},
			Subject:   "Hello",
			BodyHTML:  "<p>hi</p>",
			BodyPlain: "hi",
		})
		assert.Equal(t, "default@example.com", message.From)
		assert.Equal(t, "a@example.com,b@example.com", message.To)
		assert.Equal(t, "Hello", message.Subject)
		assert.Equal(t, "<p>hi</p>", message.HTMLBody)
		assert.Equal(t, "hi", message.TextBody)
		assert.Empty(t, message.Cc)
		assert.Empty(t, message.Bcc)
		assert.Nil(t, message.Attachments)
		assert.True(t, message.TrackOpens, "open tracking defaults to on")
		assert.Empty(t, message.Tag)
		assert.Empty(t, message.TrackLinks)
		assert.Empty(t, message.MessageStream)
	})

	t.Run("from override", func(t *testing.T) {
		t.Parallel()

		message := provider.buildPostmarkMessage(&email_dto.SendParams{From: &override, To: []string{"a@example.com"}})
		assert.Equal(t, "override@example.com", message.From)
	})

	t.Run("cc and bcc joined", func(t *testing.T) {
		t.Parallel()

		message := provider.buildPostmarkMessage(&email_dto.SendParams{
			To:  []string{"a@example.com"},
			Cc:  []string{"c1@example.com", "c2@example.com"},
			Bcc: []string{"b1@example.com", "b2@example.com"},
		})
		assert.Equal(t, "c1@example.com,c2@example.com", message.Cc)
		assert.Equal(t, "b1@example.com,b2@example.com", message.Bcc)
	})
}

func TestAddAttachments(t *testing.T) {
	t.Parallel()

	t.Run("regular and inline", func(t *testing.T) {
		t.Parallel()

		var message postmark.Email
		addAttachments(&message, []email_dto.Attachment{
			{Filename: "report.pdf", MIMEType: "application/pdf", Content: []byte("pdf-bytes")},
			{Filename: "logo.png", MIMEType: "image/png", Content: []byte("png-bytes"), ContentID: "logo"},
		})

		require.Len(t, message.Attachments, 2)
		assert.Equal(t, postmark.Attachment{
			Name:        "report.pdf",
			Content:     base64.StdEncoding.EncodeToString([]byte("pdf-bytes")),
			ContentType: "application/pdf",
			ContentID:   "",
		}, message.Attachments[0])
		assert.Equal(t, postmark.Attachment{
			Name:        "logo.png",
			Content:     base64.StdEncoding.EncodeToString([]byte("png-bytes")),
			ContentType: "image/png",
			ContentID:   "cid:logo",
		}, message.Attachments[1])
	})

	t.Run("none leaves attachments nil", func(t *testing.T) {
		t.Parallel()

		var message postmark.Email
		addAttachments(&message, nil)
		assert.Nil(t, message.Attachments)
	})
}

func TestApplyProviderOptions(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		options map[string]any
		name    string
		want    postmark.Email
	}{
		{
			name:    "nil options leave defaults",
			options: nil,
			want:    postmark.Email{TrackOpens: true},
		},
		{
			name: "every option applied",
			options: map[string]any{
				optionKeyTag:           "contact",
				optionKeyTrackOpens:    false,
				optionKeyTrackLinks:    "HtmlAndText",
				optionKeyMessageStream: "outbound",
			},
			want: postmark.Email{Tag: "contact", TrackOpens: false, TrackLinks: "HtmlAndText", MessageStream: "outbound"},
		},
		{
			name: "wrong-typed values ignored",
			options: map[string]any{
				optionKeyTag:           42,
				optionKeyTrackOpens:    "false",
				optionKeyTrackLinks:    true,
				optionKeyMessageStream: []string{"outbound"},
			},
			want: postmark.Email{TrackOpens: true},
		},
		{
			name:    "unknown keys ignored",
			options: map[string]any{"unknown": "value"},
			want:    postmark.Email{TrackOpens: true},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			message := postmark.Email{TrackOpens: true}
			applyProviderOptions(&message, tc.options)
			assert.Equal(t, tc.want, message)
		})
	}
}

func TestValidateSendParams(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		params  *email_dto.SendParams
		wantErr error
		name    string
	}{
		{name: "valid plain", params: &email_dto.SendParams{To: []string{"a@example.com"}, BodyPlain: "hi"}},
		{name: "valid html", params: &email_dto.SendParams{To: []string{"a@example.com"}, BodyHTML: "<p>hi</p>"}},
		{name: "no recipient", params: &email_dto.SendParams{BodyPlain: "hi"}, wantErr: email_domain.ErrRecipientRequired},
		{name: "no body", params: &email_dto.SendParams{To: []string{"a@example.com"}}, wantErr: email_domain.ErrBodyRequired},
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

func TestPostmarkProvider_Send(t *testing.T) {
	t.Parallel()

	t.Run("sends the built message", func(t *testing.T) {
		t.Parallel()

		provider, fake := newTestPostmarkProvider(t, nil)
		err := provider.Send(t.Context(), &email_dto.SendParams{
			To:              []string{"to@example.com"},
			Cc:              []string{"cc@example.com"},
			ReplyTo:         []string{"visitor@example.org"},
			Subject:         "Hello",
			BodyHTML:        "<p>hi</p>",
			BodyPlain:       "hi",
			ProviderOptions: map[string]any{optionKeyTag: "contact", optionKeyMessageStream: "outbound"},
		})
		require.NoError(t, err)

		sent := fake.sent()
		require.Len(t, sent, 1)
		assert.Equal(t, "/email", sent[0].path)
		assert.Equal(t, "server-token", sent[0].header.Get("X-Postmark-Server-Token"))
		message := sent[0].message
		assert.Equal(t, "sender@example.com", message.From)
		assert.Equal(t, "to@example.com", message.To)
		assert.Equal(t, "cc@example.com", message.Cc)
		assert.Equal(t, "visitor@example.org", message.ReplyTo)
		assert.Equal(t, "Hello", message.Subject)
		assert.Equal(t, "<p>hi</p>", message.HTMLBody)
		assert.Equal(t, "hi", message.TextBody)
		assert.Equal(t, "contact", message.Tag)
		assert.Equal(t, "outbound", message.MessageStream)
	})

	t.Run("invalid params are not sent", func(t *testing.T) {
		t.Parallel()

		provider, fake := newTestPostmarkProvider(t, nil)
		err := provider.Send(t.Context(), &email_dto.SendParams{Subject: "no recipient", BodyPlain: "hi"})
		require.ErrorIs(t, err, email_domain.ErrRecipientRequired)

		err = provider.Send(t.Context(), &email_dto.SendParams{To: []string{"to@example.com"}})
		require.ErrorIs(t, err, email_domain.ErrBodyRequired)

		assert.Empty(t, fake.sent())
	})

	t.Run("error code in a 200 response", func(t *testing.T) {
		t.Parallel()

		provider, _ := newTestPostmarkProvider(t, func(postmark.Email) (int, string) {
			return http.StatusOK, `{"ErrorCode":406,"Message":"Inactive recipient"}`
		})
		err := provider.Send(t.Context(), validParams())
		require.Error(t, err)
		assert.ErrorIs(t, err, postmark.ErrEmailFailed)
		assert.Contains(t, err.Error(), "Inactive recipient")
	})

	t.Run("http error status", func(t *testing.T) {
		t.Parallel()

		provider, _ := newTestPostmarkProvider(t, func(postmark.Email) (int, string) {
			return http.StatusUnprocessableEntity, `{"ErrorCode":300,"Message":"Invalid email request"}`
		})
		err := provider.Send(t.Context(), validParams())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to send email via Postmark")
	})

	t.Run("cancelled context", func(t *testing.T) {
		t.Parallel()

		provider, fake := newTestPostmarkProvider(t, nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := provider.Send(ctx, validParams())
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, fake.sent())
	})

	t.Run("cancelled context while rate limited", func(t *testing.T) {
		t.Parallel()

		provider, fake := newTestPostmarkProvider(t, nil)
		provider.rateLimiter = email_domain.ApplyProviderOptions(email_domain.ProviderRateLimitConfig{
			CallsPerSecond: 1,
			Burst:          1,
		})
		require.NoError(t, provider.Send(t.Context(), validParams()), "the first call uses the burst")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := provider.Send(ctx, validParams())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "rate limiter wait failed")
		assert.Len(t, fake.sent(), 1)
	})
}

func TestPostmarkProvider_SupportsBulkSending(t *testing.T) {
	t.Parallel()

	assert.False(t, (&PostmarkProvider{}).SupportsBulkSending())
}

func TestPostmarkProvider_SendBulk(t *testing.T) {
	t.Parallel()

	t.Run("empty batch", func(t *testing.T) {
		t.Parallel()

		provider, fake := newTestPostmarkProvider(t, nil)
		require.NoError(t, provider.SendBulk(t.Context(), nil))
		assert.Empty(t, fake.sent())
	})

	t.Run("all succeed", func(t *testing.T) {
		t.Parallel()

		provider, fake := newTestPostmarkProvider(t, nil)
		err := provider.SendBulk(t.Context(), []*email_dto.SendParams{
			validParams("a@example.com"), validParams("b@example.com"), validParams("c@example.com"),
		})
		require.NoError(t, err)

		sent := fake.sent()
		require.Len(t, sent, 3)
		for i, want := range []string{"a@example.com", "b@example.com", "c@example.com"} {
			assert.Equal(t, want, sent[i].message.To)
			assert.Equal(t, "/email", sent[i].path, "Postmark has no batch call here; each email is sent on its own")
		}
	})

	t.Run("partial failure collects only the failures", func(t *testing.T) {
		t.Parallel()

		provider, fake := newTestPostmarkProvider(t, func(message postmark.Email) (int, string) {
			if strings.HasPrefix(message.To, "bad") {
				return http.StatusOK, `{"ErrorCode":406,"Message":"Inactive recipient"}`
			}
			return http.StatusOK, `{"MessageID":"ok","ErrorCode":0,"Message":"OK"}`
		})
		invalid := &email_dto.SendParams{To: []string{"nobody@example.com"}}

		err := provider.SendBulk(t.Context(), []*email_dto.SendParams{
			validParams("good1@example.com"),
			validParams("bad@example.com"),
			invalid,
			validParams("good2@example.com"),
		})
		require.Error(t, err)

		var multiError *email_domain.MultiError
		require.True(t, errors.As(err, &multiError))
		assert.Equal(t, 2, multiError.Count())
		failed := multiError.GetEmails()
		require.Len(t, failed, 2)
		assert.Equal(t, []string{"bad@example.com"}, failed[0].To)
		assert.Equal(t, []string{"nobody@example.com"}, failed[1].To)
		for _, emailError := range multiError.Errors {
			assert.Equal(t, 1, emailError.Attempt)
			assert.False(t, emailError.FirstAttempt.IsZero())
		}

		assert.Len(t, fake.sent(), 3, "the invalid email never reaches Postmark; the others are all attempted")
	})
}

func TestPostmarkProvider_Close(t *testing.T) {
	t.Parallel()

	provider, _ := newTestPostmarkProvider(t, nil)
	require.NoError(t, provider.Send(t.Context(), validParams()))
	assert.NoError(t, provider.Close(t.Context()))

	assert.NoError(t, (&PostmarkProvider{}).Close(t.Context()), "a provider without a client closes cleanly")
	assert.NoError(t, (&PostmarkProvider{client: &postmark.Client{}}).Close(t.Context()))
}
