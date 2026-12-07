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

package email_provider_sendgrid

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/sendgrid/sendgrid-go/helpers/mail"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/email/email_dto"
)

var (
	errTestTimeout = errors.New("test timeout elapsed")
)

func TestBuildSendGridMessage_ReplyTo(t *testing.T) {
	t.Parallel()

	single := buildSendGridMessage("from@example.com", &email_dto.SendParams{
		To: []string{"to@example.com"}, ReplyTo: []string{"visitor@example.org"}, BodyPlain: "hi",
	})
	require.NotNil(t, single.ReplyTo)
	assert.Equal(t, "visitor@example.org", single.ReplyTo.Address)
	assert.Empty(t, single.ReplyToList, "reply_to and reply_to_list must not both be set")

	multiple := buildSendGridMessage("from@example.com", &email_dto.SendParams{
		To: []string{"to@example.com"}, ReplyTo: []string{"a@example.org", "b@example.org"}, BodyPlain: "hi",
	})
	assert.Nil(t, multiple.ReplyTo, "reply_to and reply_to_list must not both be set")
	require.Len(t, multiple.ReplyToList, 2)
	assert.Equal(t, "a@example.org", multiple.ReplyToList[0].Address)
	assert.Equal(t, "b@example.org", multiple.ReplyToList[1].Address)

	none := buildSendGridMessage("from@example.com", &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "hi"})
	assert.Nil(t, none.ReplyTo)
	assert.Empty(t, none.ReplyToList)
}

func TestCanUseBulkSending_RequiresMatchingReplyTo(t *testing.T) {
	t.Parallel()

	provider := &SendGridProvider{}
	email := func(replyTo ...string) *email_dto.SendParams {
		return &email_dto.SendParams{To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B", ReplyTo: replyTo}
	}

	assert.True(t, provider.canUseBulkSending([]*email_dto.SendParams{email("r@example.org"), email("r@example.org")}))
	assert.False(t, provider.canUseBulkSending([]*email_dto.SendParams{email("r@example.org"), email("other@example.org")}),
		"one message-level Reply-To cannot serve emails with different reply targets")
	assert.False(t, provider.canUseBulkSending([]*email_dto.SendParams{email("r@example.org"), email()}))
}

type sendGridRequest struct {
	From             sendGridAddress         `json:"from"`
	ReplyTo          *sendGridAddress        `json:"reply_to"`
	Subject          string                  `json:"subject"`
	Personalizations []sendGridPersonalising `json:"personalizations"`
	Content          []sendGridContent       `json:"content"`
	Attachments      []sendGridAttachment    `json:"attachments"`
}

type sendGridAddress struct {
	Email string `json:"email"`
}

type sendGridPersonalising struct {
	To  []sendGridAddress `json:"to"`
	CC  []sendGridAddress `json:"cc"`
	BCC []sendGridAddress `json:"bcc"`
}

type sendGridContent struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type sendGridAttachment struct {
	Content     string `json:"content"`
	Type        string `json:"type"`
	Filename    string `json:"filename"`
	Disposition string `json:"disposition"`
	ContentID   string `json:"content_id"`
}

type fakeSendGrid struct {
	statusFor func(index int, request sendGridRequest) int
	requests  []sendGridRequest
	authKeys  []string
	mu        sync.Mutex
}

func (f *fakeSendGrid) handle(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var request sendGridRequest
		if err := json.Unmarshal(body, &request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		f.mu.Lock()
		index := len(f.requests)
		f.requests = append(f.requests, request)
		f.authKeys = append(f.authKeys, r.Header.Get("Authorization"))
		statusFor := f.statusFor
		f.mu.Unlock()

		status := http.StatusAccepted
		if statusFor != nil {
			status = statusFor(index, request)
		}
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"status":%d}`, status)
	}
}

func (f *fakeSendGrid) recorded() []sendGridRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sendGridRequest(nil), f.requests...)
}

func newFakeSendGridProvider(t *testing.T, statusFor func(int, sendGridRequest) int) (*SendGridProvider, *fakeSendGrid) {
	t.Helper()

	fake := &fakeSendGrid{statusFor: statusFor}
	server := httptest.NewServer(fake.handle(t))
	t.Cleanup(server.Close)

	port, err := NewSendGridProvider(t.Context(), SendGridProviderArgs{
		APIKey:    "SG.test-key",
		FromEmail: "default@example.com",
	}, email_domain.WithUnlimitedRate())
	require.NoError(t, err)
	provider, ok := port.(*SendGridProvider)
	require.True(t, ok)
	provider.client.BaseURL = server.URL + "/v3/mail/send"
	return provider, fake
}

func addresses(list []sendGridAddress) []string {
	out := make([]string, 0, len(list))
	for _, address := range list {
		out = append(out, address.Email)
	}
	return out
}

func bulkEmail(to string) *email_dto.SendParams {
	return &email_dto.SendParams{To: []string{to}, Subject: "Newsletter", BodyPlain: "plain", BodyHTML: "<p>html</p>"}
}

func TestNewSendGridProvider_Validation(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		arguments SendGridProviderArgs
		wantErr   string
	}{
		{name: "missing API key", arguments: SendGridProviderArgs{FromEmail: "from@example.com"}, wantErr: "API key"},
		{name: "missing from email", arguments: SendGridProviderArgs{APIKey: "SG.key"}, wantErr: "from email"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			provider, err := NewSendGridProvider(t.Context(), tc.arguments)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
			assert.Nil(t, provider)
		})
	}
}

func TestNewSendGridProvider_Success(t *testing.T) {
	t.Parallel()

	port, err := NewSendGridProvider(t.Context(), SendGridProviderArgs{APIKey: "SG.key", FromEmail: "from@example.com"})
	require.NoError(t, err)
	provider, ok := port.(*SendGridProvider)
	require.True(t, ok)

	assert.Equal(t, "from@example.com", provider.fromEmail)
	assert.NotNil(t, provider.client)
	assert.NotNil(t, provider.rateLimiter)
	assert.True(t, provider.SupportsBulkSending())
	assert.NoError(t, provider.Close(t.Context()))
}

func TestValidateSendParams(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantErr error
		params  *email_dto.SendParams
		name    string
	}{
		{name: "no recipients", params: &email_dto.SendParams{BodyPlain: "b"}, wantErr: email_domain.ErrRecipientRequired},
		{name: "no body", params: &email_dto.SendParams{To: []string{"to@example.com"}}, wantErr: email_domain.ErrBodyRequired},
		{name: "plain only", params: &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "b"}},
		{name: "html only", params: &email_dto.SendParams{To: []string{"to@example.com"}, BodyHTML: "<p>b</p>"}},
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

func TestIsSuccessStatusCode(t *testing.T) {
	t.Parallel()

	for code, want := range map[int]bool{199: false, 200: true, 202: true, 299: true, 300: false, 400: false, 500: false} {
		assert.Equal(t, want, isSuccessStatusCode(code), "status %d", code)
	}
}

func TestDetermineSender(t *testing.T) {
	t.Parallel()

	provider := &SendGridProvider{fromEmail: "default@example.com"}
	override := "override@example.com"

	assert.Equal(t, "default@example.com", provider.determineSender(&email_dto.SendParams{}))
	assert.Equal(t, "override@example.com", provider.determineSender(&email_dto.SendParams{From: &override}))
}

func TestBuildSendGridMessage_RecipientsAndContent(t *testing.T) {
	t.Parallel()

	message := buildSendGridMessage("from@example.com", &email_dto.SendParams{
		To:        []string{"a@example.com", "b@example.com"},
		Cc:        []string{"cc@example.com"},
		Bcc:       []string{"bcc@example.com"},
		Subject:   "Subject line",
		BodyPlain: "plain body",
		BodyHTML:  "<p>html body</p>",
	})

	assert.Equal(t, "from@example.com", message.From.Address)
	assert.Equal(t, "Subject line", message.Subject)
	require.Len(t, message.Personalizations, 1, "a single send uses one personalisation")
	personalisation := message.Personalizations[0]
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, mailAddresses(personalisation.To))
	assert.Equal(t, []string{"cc@example.com"}, mailAddresses(personalisation.CC))
	assert.Equal(t, []string{"bcc@example.com"}, mailAddresses(personalisation.BCC))

	require.Len(t, message.Content, 2)
	assert.Equal(t, contentTypePlain, message.Content[0].Type, "SendGrid requires text/plain before text/html")
	assert.Equal(t, "plain body", message.Content[0].Value)
	assert.Equal(t, contentTypeHTML, message.Content[1].Type)
	assert.Equal(t, "<p>html body</p>", message.Content[1].Value)
}

func TestBuildSendGridMessage_ContentOmitsEmptyParts(t *testing.T) {
	t.Parallel()

	htmlOnly := buildSendGridMessage("from@example.com", &email_dto.SendParams{To: []string{"to@example.com"}, BodyHTML: "<p>x</p>"})
	require.Len(t, htmlOnly.Content, 1)
	assert.Equal(t, contentTypeHTML, htmlOnly.Content[0].Type)

	plainOnly := buildSendGridMessage("from@example.com", &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "x"})
	require.Len(t, plainOnly.Content, 1)
	assert.Equal(t, contentTypePlain, plainOnly.Content[0].Type)
}

func TestBuildSendGridMessage_Attachments(t *testing.T) {
	t.Parallel()

	message := buildSendGridMessage("from@example.com", &email_dto.SendParams{
		To:        []string{"to@example.com"},
		BodyPlain: "x",
		Attachments: []email_dto.Attachment{
			{Filename: "report.pdf", MIMEType: "application/pdf", Content: []byte("pdf-bytes")},
			{Filename: "logo.png", MIMEType: "image/png", Content: []byte("png-bytes"), ContentID: "logo"},
		},
	})

	require.Len(t, message.Attachments, 2)

	regular := message.Attachments[0]
	assert.Equal(t, "report.pdf", regular.Filename)
	assert.Equal(t, "application/pdf", regular.Type)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("pdf-bytes")), regular.Content)
	assert.Empty(t, regular.ContentID)
	assert.Empty(t, regular.Disposition, "regular attachments keep SendGrid's default disposition")

	inline := message.Attachments[1]
	assert.Equal(t, "logo", inline.ContentID)
	assert.Equal(t, dispositionInline, inline.Disposition)
	assert.Equal(t, base64.StdEncoding.EncodeToString([]byte("png-bytes")), inline.Content)
}

func mailAddresses(list []*mail.Email) []string {
	out := make([]string, 0, len(list))
	for _, address := range list {
		out = append(out, address.Address)
	}
	return out
}

func TestSendGridProvider_SendPostsMessage(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	override := "override@example.com"

	err := provider.Send(t.Context(), &email_dto.SendParams{
		From:      &override,
		To:        []string{"to@example.com"},
		ReplyTo:   []string{"visitor@example.org"},
		Subject:   "Hello",
		BodyPlain: "plain",
	})
	require.NoError(t, err)

	requests := fake.recorded()
	require.Len(t, requests, 1)
	request := requests[0]
	assert.Equal(t, "override@example.com", request.From.Email)
	assert.Equal(t, "Hello", request.Subject)
	require.NotNil(t, request.ReplyTo)
	assert.Equal(t, "visitor@example.org", request.ReplyTo.Email)
	require.Len(t, request.Personalizations, 1)
	assert.Equal(t, []string{"to@example.com"}, addresses(request.Personalizations[0].To))
	assert.Equal(t, "Bearer SG.test-key", fake.authKeys[0])
}

func TestSendGridProvider_SendUsesDefaultSender(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)

	require.NoError(t, provider.Send(t.Context(), &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "x"}))

	requests := fake.recorded()
	require.Len(t, requests, 1)
	assert.Equal(t, "default@example.com", requests[0].From.Email)
}

func TestSendGridProvider_SendRejectsInvalidParamsWithoutCallingAPI(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)

	err := provider.Send(t.Context(), &email_dto.SendParams{BodyPlain: "x"})
	require.ErrorIs(t, err, email_domain.ErrRecipientRequired)

	err = provider.Send(t.Context(), &email_dto.SendParams{To: []string{"to@example.com"}})
	require.ErrorIs(t, err, email_domain.ErrBodyRequired)

	assert.Empty(t, fake.recorded())
}

func TestSendGridProvider_SendNonSuccessStatus(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()

			provider, _ := newFakeSendGridProvider(t, func(int, sendGridRequest) int { return status })

			err := provider.Send(t.Context(), &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "x"})
			require.Error(t, err)
			assert.Contains(t, err.Error(), fmt.Sprintf("non-success status code from SendGrid: %d", status))
		})
	}
}

func TestSendGridProvider_SendTransportError(t *testing.T) {
	t.Parallel()

	provider, _ := newFakeSendGridProvider(t, nil)
	provider.client.BaseURL = "http://127.0.0.1:1/v3/mail/send"

	err := provider.Send(t.Context(), &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "x"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to send email via SendGrid")
}

func TestSendGridProvider_SendRateLimiterCancelled(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	provider.rateLimiter = email_domain.ApplyProviderOptions(email_domain.ProviderRateLimitConfig{}, email_domain.WithRateLimit(0.001, 1))

	params := &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "x"}
	require.NoError(t, provider.Send(t.Context(), params), "the first call uses the burst token")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := provider.Send(ctx, params)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rate limiter wait failed")
	assert.Len(t, fake.recorded(), 1, "a rate-limited send must not reach the API")
}

func TestSendGridProvider_SendBulkEmpty(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)

	require.NoError(t, provider.SendBulk(t.Context(), nil))
	require.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{}))
	assert.Empty(t, fake.recorded())
}

func TestSendGridProvider_SendBulkIdenticalUsesPersonalisations(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	first := bulkEmail("a@example.com")
	first.Cc = []string{"a-cc@example.com"}
	first.ReplyTo = []string{"replies@example.org"}
	second := bulkEmail("b@example.com")
	second.Bcc = []string{"b-bcc@example.com"}
	second.ReplyTo = []string{"replies@example.org"}
	third := bulkEmail("c@example.com")
	third.ReplyTo = []string{"replies@example.org"}

	require.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{first, second, third}))

	requests := fake.recorded()
	require.Len(t, requests, 1, "identical emails go out in one request")
	request := requests[0]
	assert.Equal(t, "Newsletter", request.Subject)
	assert.Equal(t, "default@example.com", request.From.Email)
	require.NotNil(t, request.ReplyTo)
	assert.Equal(t, "replies@example.org", request.ReplyTo.Email)
	require.Len(t, request.Content, 2)
	assert.Equal(t, contentTypePlain, request.Content[0].Type)

	require.Len(t, request.Personalizations, 3, "one personalisation per email")
	assert.Equal(t, []string{"a@example.com"}, addresses(request.Personalizations[0].To))
	assert.Equal(t, []string{"a-cc@example.com"}, addresses(request.Personalizations[0].CC))
	assert.Empty(t, request.Personalizations[0].BCC)
	assert.Equal(t, []string{"b@example.com"}, addresses(request.Personalizations[1].To))
	assert.Equal(t, []string{"b-bcc@example.com"}, addresses(request.Personalizations[1].BCC))
	assert.Empty(t, request.Personalizations[1].CC)
	assert.Equal(t, []string{"c@example.com"}, addresses(request.Personalizations[2].To))
}

func TestSendGridProvider_SendBulkUsesSharedFromOverride(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	override := "campaigns@example.com"
	first, second := bulkEmail("a@example.com"), bulkEmail("b@example.com")
	first.From, second.From = &override, &override

	require.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{first, second}))

	requests := fake.recorded()
	require.Len(t, requests, 1)
	assert.Equal(t, "campaigns@example.com", requests[0].From.Email)
}

func TestSendGridProvider_SendBulkDifferingEmailsSentIndividually(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	first := bulkEmail("a@example.com")
	second := bulkEmail("b@example.com")
	second.Subject = "Different subject"

	require.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{first, second}))

	requests := fake.recorded()
	require.Len(t, requests, 2, "emails that differ are sent one request each")
	assert.Equal(t, "Newsletter", requests[0].Subject)
	assert.Equal(t, "Different subject", requests[1].Subject)
	for _, request := range requests {
		assert.Len(t, request.Personalizations, 1)
	}
}

func TestSendGridProvider_SendBulkSingleEmailSentIndividually(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)

	require.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{bulkEmail("a@example.com")}))

	requests := fake.recorded()
	require.Len(t, requests, 1)
	assert.Equal(t, []string{"a@example.com"}, addresses(requests[0].Personalizations[0].To))
}

func TestSendGridProvider_SendBulkIndividualPartialFailure(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, func(_ int, request sendGridRequest) int {
		if request.Subject == "fails" {
			return http.StatusBadRequest
		}
		return http.StatusAccepted
	})

	firstAccepted := bulkEmail("a@example.com")
	firstAccepted.Subject = "first"
	bad := bulkEmail("b@example.com")
	bad.Subject = "fails"
	secondAccepted := bulkEmail("c@example.com")
	secondAccepted.Subject = "third"
	invalid := &email_dto.SendParams{Subject: "no recipient", BodyPlain: "x"}

	err := provider.SendBulk(t.Context(), []*email_dto.SendParams{firstAccepted, bad, secondAccepted, invalid})
	require.Error(t, err)

	var multiError *email_domain.MultiError
	require.ErrorAs(t, err, &multiError)
	require.Len(t, multiError.Errors, 2, "only the failing and the invalid email are reported")
	assert.Equal(t, "fails", multiError.Errors[0].Email.Subject)
	assert.Contains(t, multiError.Errors[0].Error.Error(), "400")
	assert.Equal(t, 1, multiError.Errors[0].Attempt)
	assert.Equal(t, "no recipient", multiError.Errors[1].Email.Subject)
	assert.ErrorIs(t, multiError.Errors[1].Error, email_domain.ErrRecipientRequired)

	assert.Len(t, fake.recorded(), 3, "the other emails are still sent; the invalid one never reaches the API")
}

func TestSendGridProvider_SendBulkPersonalisedNonSuccessStatus(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, func(int, sendGridRequest) int { return http.StatusInternalServerError })

	err := provider.SendBulk(t.Context(), []*email_dto.SendParams{bulkEmail("a@example.com"), bulkEmail("b@example.com")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to send bulk batch 0")
	assert.Contains(t, err.Error(), "non-success status code from SendGrid bulk: 500")
	assert.Len(t, fake.recorded(), 1)
}

func TestSendGridProvider_SendBulkPersonalisedTransportError(t *testing.T) {
	t.Parallel()

	provider, _ := newFakeSendGridProvider(t, nil)
	provider.client.BaseURL = "http://127.0.0.1:1/v3/mail/send"

	err := provider.SendBulk(t.Context(), []*email_dto.SendParams{bulkEmail("a@example.com"), bulkEmail("b@example.com")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to send bulk email via SendGrid")
}

func TestSendGridProvider_SendBulkPersonalisedCancelledContext(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := provider.SendBulk(ctx, []*email_dto.SendParams{bulkEmail("a@example.com"), bulkEmail("b@example.com")})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, fake.recorded())
}

func TestSendGridProvider_SendBulkSplitsAtMaxBatchSize(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	emails := make([]*email_dto.SendParams, maxBatchSize+1)
	for i := range emails {
		emails[i] = bulkEmail(fmt.Sprintf("user%d@example.com", i))
	}

	require.NoError(t, provider.SendBulk(t.Context(), emails))

	requests := fake.recorded()
	require.Len(t, requests, 2, "%d emails need two batches", maxBatchSize+1)
	assert.Len(t, requests[0].Personalizations, maxBatchSize)
	assert.Len(t, requests[1].Personalizations, 1, "the remaining single email is sent on its own")
	assert.Equal(t, []string{fmt.Sprintf("user%d@example.com", maxBatchSize)}, addresses(requests[1].Personalizations[0].To))
}

func TestSendGridProvider_SendBulkStopsAtFirstFailingBatch(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, func(index int, _ sendGridRequest) int {
		if index == 0 {
			return http.StatusBadRequest
		}
		return http.StatusAccepted
	})
	emails := make([]*email_dto.SendParams, maxBatchSize*2)
	for i := range emails {
		emails[i] = bulkEmail(fmt.Sprintf("user%d@example.com", i))
	}

	err := provider.SendBulk(t.Context(), emails)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to send bulk batch 0")
	assert.Len(t, fake.recorded(), 1, "later batches are not attempted after a batch fails")
}

func TestGroupEmailsForBulkSending(t *testing.T) {
	t.Parallel()

	provider := &SendGridProvider{}
	newEmails := func(n int) []*email_dto.SendParams {
		emails := make([]*email_dto.SendParams, n)
		for i := range emails {
			emails[i] = bulkEmail(fmt.Sprintf("user%d@example.com", i))
		}
		return emails
	}

	testCases := []struct {
		name  string
		sizes []int
		count int
	}{
		{name: "empty", count: 0, sizes: []int{}},
		{name: "one", count: 1, sizes: []int{1}},
		{name: "exactly one batch", count: maxBatchSize, sizes: []int{maxBatchSize}},
		{name: "one over", count: maxBatchSize + 1, sizes: []int{maxBatchSize, 1}},
		{name: "two and a half", count: maxBatchSize*2 + maxBatchSize/2, sizes: []int{maxBatchSize, maxBatchSize, maxBatchSize / 2}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			emails := newEmails(tc.count)
			batches := provider.groupEmailsForBulkSending(emails)

			sizes := make([]int, 0, len(batches))
			for _, batch := range batches {
				sizes = append(sizes, len(batch))
			}
			assert.Equal(t, tc.sizes, sizes)
			if tc.count > 0 {
				assert.Same(t, emails[0], batches[0][0], "order is preserved")
				last := batches[len(batches)-1]
				assert.Same(t, emails[tc.count-1], last[len(last)-1])
			}
		})
	}
}

func TestCanUseBulkSending(t *testing.T) {
	t.Parallel()

	provider := &SendGridProvider{}
	from := func(address string) *string { return &address }

	testCases := []struct {
		modify func(second *email_dto.SendParams)
		name   string
		want   bool
	}{
		{name: "identical", modify: func(*email_dto.SendParams) {}, want: true},
		{name: "different recipients only", modify: func(s *email_dto.SendParams) { s.To = []string{"other@example.com"} }, want: true},
		{name: "different subject", modify: func(s *email_dto.SendParams) { s.Subject = "other" }, want: false},
		{name: "different html", modify: func(s *email_dto.SendParams) { s.BodyHTML = "<p>other</p>" }, want: false},
		{name: "different plain", modify: func(s *email_dto.SendParams) { s.BodyPlain = "other" }, want: false},
		{name: "from set on one only", modify: func(s *email_dto.SendParams) { s.From = from("x@example.com") }, want: false},
		{name: "reply-to set on one only", modify: func(s *email_dto.SendParams) { s.ReplyTo = []string{"r@example.org"} }, want: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			first, second := bulkEmail("a@example.com"), bulkEmail("b@example.com")
			tc.modify(second)
			assert.Equal(t, tc.want, provider.canUseBulkSending([]*email_dto.SendParams{first, second}))
		})
	}

	t.Run("same from override", func(t *testing.T) {
		t.Parallel()

		first, second := bulkEmail("a@example.com"), bulkEmail("b@example.com")
		first.From, second.From = from("x@example.com"), from("x@example.com")
		assert.True(t, provider.canUseBulkSending([]*email_dto.SendParams{first, second}))
		second.From = from("y@example.com")
		assert.False(t, provider.canUseBulkSending([]*email_dto.SendParams{first, second}))
	})

	t.Run("one or no emails", func(t *testing.T) {
		t.Parallel()

		assert.False(t, provider.canUseBulkSending(nil))
		assert.False(t, provider.canUseBulkSending([]*email_dto.SendParams{bulkEmail("a@example.com")}))
	})
}

func TestSendBulkBatch_Empty(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	require.NoError(t, provider.sendBulkBatch(t.Context(), nil))
	assert.Empty(t, fake.recorded())
}

func TestRecordMetricsDoNotPanic(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	assert.NotPanics(t, func() {
		recordSendMetrics(ctx, 1, nil, metricTypeSingle)
		recordSendMetrics(ctx, 1, errors.New("boom"), metricTypeSingle)
		recordSendMetrics(ctx, 1, nil, metricTypeBulk)
		recordBulkSendMetrics(ctx, 1, 3, nil)
		recordBulkSendMetrics(ctx, 1, 3, errors.New("boom"))
	})
}

func TestSendGridProvider_SendBulkMergesEmailsWithDifferentAttachments(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	first, second := bulkEmail("a@example.com"), bulkEmail("b@example.com")
	first.Attachments = []email_dto.Attachment{{Filename: "invoice-a.pdf", MIMEType: "application/pdf", Content: []byte("a")}}
	second.Attachments = []email_dto.Attachment{{Filename: "invoice-b.pdf", MIMEType: "application/pdf", Content: []byte("b")}}

	require.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{first, second}))

	requests := fake.recorded()
	require.Len(t, requests, 2, "emails with different attachments must not share one request")
}

func TestSendGridProvider_SendBulkRespectsRecipientLimit(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	emails := make([]*email_dto.SendParams, maxBatchSize)
	for i := range emails {
		emails[i] = bulkEmail(fmt.Sprintf("user%d@example.com", i))
		emails[i].Cc = []string{fmt.Sprintf("manager%d@example.com", i)}
	}

	require.NoError(t, provider.SendBulk(t.Context(), emails))

	for _, request := range fake.recorded() {
		total := 0
		for _, personalisation := range request.Personalizations {
			total += len(personalisation.To) + len(personalisation.CC) + len(personalisation.BCC)
		}
		assert.LessOrEqual(t, total, 1000, "a request must not exceed SendGrid's 1000-recipient limit")
	}
}

func TestGroupEmailsForBulkSending_RecipientLimit(t *testing.T) {
	t.Parallel()

	provider := &SendGridProvider{}
	withRecipients := func(n int) *email_dto.SendParams {
		to := make([]string, n)
		for i := range to {
			to[i] = fmt.Sprintf("user%d@example.com", i)
		}
		return &email_dto.SendParams{To: to, BodyPlain: "x"}
	}
	sizes := func(batches [][]*email_dto.SendParams) []int {
		out := make([]int, 0, len(batches))
		for _, batch := range batches {
			out = append(out, len(batch))
		}
		return out
	}

	exact := []*email_dto.SendParams{withRecipients(600), withRecipients(400)}
	assert.Equal(t, []int{2}, sizes(provider.groupEmailsForBulkSending(exact)))

	over := []*email_dto.SendParams{withRecipients(600), withRecipients(401), withRecipients(1)}
	assert.Equal(t, []int{1, 2}, sizes(provider.groupEmailsForBulkSending(over)))

	oversized := []*email_dto.SendParams{withRecipients(1), withRecipients(maxRecipientsPerRequest + 5), withRecipients(1)}
	assert.Equal(t, []int{1, 1, 1}, sizes(provider.groupEmailsForBulkSending(oversized)))

	mixed := &email_dto.SendParams{To: []string{"to@example.com"}, Cc: []string{"cc@example.com"}, Bcc: []string{"bcc@example.com"}}
	assert.Equal(t, 3, recipientCount(mixed))
}

func TestCanUseBulkSending_RequiresValidEmailsAndMatchingAttachments(t *testing.T) {
	t.Parallel()

	provider := &SendGridProvider{}
	attachment := func(content string) []email_dto.Attachment {
		return []email_dto.Attachment{{Filename: "a.pdf", MIMEType: "application/pdf", Content: []byte(content)}}
	}

	same1, same2 := bulkEmail("a@example.com"), bulkEmail("b@example.com")
	same1.Attachments, same2.Attachments = attachment("x"), attachment("x")
	assert.True(t, provider.canUseBulkSending([]*email_dto.SendParams{same1, same2}))

	differ := bulkEmail("c@example.com")
	differ.Attachments = attachment("y")
	assert.False(t, provider.canUseBulkSending([]*email_dto.SendParams{same1, differ}))

	invalid := bulkEmail("d@example.com")
	invalid.To = nil
	assert.False(t, provider.canUseBulkSending([]*email_dto.SendParams{bulkEmail("e@example.com"), invalid}))
	assert.False(t, provider.canUseBulkSending([]*email_dto.SendParams{invalid, bulkEmail("e@example.com")}))
}

func TestSendGridProvider_SendBulkInvalidEmailDoesNotBlockOthers(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	invalid := bulkEmail("unused@example.com")
	invalid.To = nil

	err := provider.SendBulk(t.Context(), []*email_dto.SendParams{bulkEmail("a@example.com"), invalid, bulkEmail("b@example.com")})
	require.Error(t, err)

	requests := fake.recorded()
	require.Len(t, requests, 2)
	assert.Equal(t, []string{"a@example.com"}, addresses(requests[0].Personalizations[0].To))
	assert.Equal(t, []string{"b@example.com"}, addresses(requests[1].Personalizations[0].To))
}

func TestSendGridProvider_SendBulkPersonalisedWaitsForRateLimiter(t *testing.T) {
	t.Parallel()

	provider, fake := newFakeSendGridProvider(t, nil)
	provider.rateLimiter = email_domain.ApplyProviderOptions(email_domain.ProviderRateLimitConfig{}, email_domain.WithRateLimit(0.001, 1))
	batch := []*email_dto.SendParams{bulkEmail("a@example.com"), bulkEmail("b@example.com")}

	require.NoError(t, provider.SendBulk(t.Context(), batch))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := provider.SendBulk(ctx, batch)
	require.Error(t, err)
	assert.Len(t, fake.recorded(), 1, "a rate-limited bulk request must not reach the API")
}

func TestSendGridProvider_SendHonoursContextDeadline(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })

	provider, _ := newFakeSendGridProvider(t, nil)
	provider.client.BaseURL = server.URL + "/v3/mail/send"

	ctx, cancel := context.WithTimeoutCause(t.Context(), 50*time.Millisecond, errTestTimeout)
	defer cancel()

	start := time.Now()
	err := provider.Send(ctx, &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "x"})
	require.Error(t, err)
	assert.ErrorIs(t, err, errTestTimeout)
	assert.Less(t, time.Since(start), time.Second)
}
