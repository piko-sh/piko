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
package email_provider_ses

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/email/email_dto"
)

type fakeSES struct {
	server   *httptest.Server
	failWhen func(url.Values) bool
	requests []url.Values
	auth     []string
	mu       sync.Mutex
}

func newFakeSES(t *testing.T, failWhen func(url.Values) bool) *fakeSES {
	t.Helper()

	fake := &fakeSES{failWhen: failWhen}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.handle))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeSES) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	f.mu.Lock()
	f.requests = append(f.requests, form)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.mu.Unlock()

	w.Header().Set("Content-Type", "text/xml")
	if f.failWhen != nil && f.failWhen(form) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `<ErrorResponse xmlns="http://ses.amazonaws.com/doc/2010-12-01/">`+
			`<Error><Type>Sender</Type><Code>MessageRejected</Code><Message>Email address is not verified.</Message></Error>`+
			`<RequestId>r-err</RequestId></ErrorResponse>`)
		return
	}
	action := form.Get("Action")
	_, _ = io.WriteString(w, "<"+action+"Response xmlns=\"http://ses.amazonaws.com/doc/2010-12-01/\"><"+action+
		"Result><MessageId>m-1</MessageId></"+action+"Result><ResponseMetadata><RequestId>r-1</RequestId></ResponseMetadata></"+
		action+"Response>")
}

func (f *fakeSES) all() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.requests...)
}

func (f *fakeSES) last() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return nil
	}
	return f.requests[len(f.requests)-1]
}

func (f *fakeSES) provider(fromEmail string) *SESProvider {
	client := ses.New(ses.Options{
		Region:           "eu-west-1",
		BaseEndpoint:     aws.String(f.server.URL),
		Credentials:      aws.AnonymousCredentials{},
		RetryMaxAttempts: 1,
	})
	return &SESProvider{client: client, fromEmail: fromEmail}
}

func newCapturingSESProvider(t *testing.T) (*SESProvider, func() url.Values) {
	t.Helper()

	fake := newFakeSES(t, nil)
	return fake.provider(""), fake.last
}

func isolateAWSEnvironment(t *testing.T) {
	t.Helper()

	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("AWS_CONFIG_FILE", missing)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", missing)
	t.Setenv("AWS_PROFILE", "")
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_ENDPOINT_URL", "")
	t.Setenv("AWS_ENDPOINT_URL_SES", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
}

func rawMessage(t *testing.T, form url.Values) string {
	t.Helper()

	raw, err := base64.StdEncoding.DecodeString(form.Get("RawMessage.Data"))
	require.NoError(t, err)
	return string(raw)
}

func TestSESProvider_SendSimpleEmailSetsReplyTo(t *testing.T) {
	t.Parallel()

	provider, lastRequest := newCapturingSESProvider(t)

	err := provider.sendSimpleEmail(t.Context(), &email_dto.SendParams{
		To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B",
		ReplyTo: []string{"a@example.org", "b@example.org"},
	}, "from@example.com")
	require.NoError(t, err)

	form := lastRequest()
	assert.Equal(t, "SendEmail", form.Get("Action"))
	assert.Equal(t, "a@example.org", form.Get("ReplyToAddresses.member.1"))
	assert.Equal(t, "b@example.org", form.Get("ReplyToAddresses.member.2"))
}

func TestSESProvider_SendRawEmailSetsReplyToHeader(t *testing.T) {
	t.Parallel()

	provider, lastRequest := newCapturingSESProvider(t)

	err := provider.sendRawEmail(t.Context(), &email_dto.SendParams{
		To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B",
		ReplyTo:     []string{"visitor@example.org"},
		Attachments: []email_dto.Attachment{{Filename: "a.txt", MIMEType: "text/plain", Content: []byte("x")}},
	}, "from@example.com")
	require.NoError(t, err)

	form := lastRequest()
	assert.Equal(t, "SendRawEmail", form.Get("Action"))
	raw, err := base64.StdEncoding.DecodeString(form.Get("RawMessage.Data"))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "Reply-To: visitor@example.org\r\n")
}

func TestSESProvider_SendSimpleEmailFields(t *testing.T) {
	t.Parallel()

	fake := newFakeSES(t, nil)
	provider := fake.provider("default@example.com")

	err := provider.Send(t.Context(), &email_dto.SendParams{
		To:        []string{"to1@example.com", "to2@example.com"},
		Cc:        []string{"cc@example.com"},
		Bcc:       []string{"bcc@example.com"},
		Subject:   "Quarterly report",
		BodyPlain: "plain body",
		BodyHTML:  "<p>html body</p>",
	})
	require.NoError(t, err)

	requests := fake.all()
	require.Len(t, requests, 1)
	form := requests[0]
	assert.Equal(t, "SendEmail", form.Get("Action"))
	assert.Equal(t, "default@example.com", form.Get("Source"))
	assert.Equal(t, "to1@example.com", form.Get("Destination.ToAddresses.member.1"))
	assert.Equal(t, "to2@example.com", form.Get("Destination.ToAddresses.member.2"))
	assert.Equal(t, "cc@example.com", form.Get("Destination.CcAddresses.member.1"))
	assert.Equal(t, "bcc@example.com", form.Get("Destination.BccAddresses.member.1"))
	assert.Equal(t, "Quarterly report", form.Get("Message.Subject.Data"))
	assert.Equal(t, charsetUTF8, form.Get("Message.Subject.Charset"))
	assert.Equal(t, "plain body", form.Get("Message.Body.Text.Data"))
	assert.Equal(t, charsetUTF8, form.Get("Message.Body.Text.Charset"))
	assert.Equal(t, "<p>html body</p>", form.Get("Message.Body.Html.Data"))
	assert.Equal(t, charsetUTF8, form.Get("Message.Body.Html.Charset"))
	assert.Empty(t, form.Get("ReplyToAddresses.member.1"))
}

func TestSESProvider_SendSimpleEmailOmitsMissingBodyPart(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		params     *email_dto.SendParams
		presentKey string
		absentKey  string
	}{
		{
			name:       "plain only",
			params:     &email_dto.SendParams{To: []string{"to@example.com"}, BodyPlain: "plain"},
			presentKey: "Message.Body.Text.Data",
			absentKey:  "Message.Body.Html.Data",
		},
		{
			name:       "html only",
			params:     &email_dto.SendParams{To: []string{"to@example.com"}, BodyHTML: "<b>html</b>"},
			presentKey: "Message.Body.Html.Data",
			absentKey:  "Message.Body.Text.Data",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := newFakeSES(t, nil)
			require.NoError(t, fake.provider("default@example.com").Send(t.Context(), tc.params))

			form := fake.last()
			assert.NotEmpty(t, form.Get(tc.presentKey))
			_, hasAbsent := form[tc.absentKey]
			assert.False(t, hasAbsent, "%s should not be sent", tc.absentKey)
		})
	}
}

func TestSESProvider_SendChoosesAPIByAttachments(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		wantAction string
		attachment []email_dto.Attachment
	}{
		{name: "no attachments uses SendEmail", wantAction: "SendEmail"},
		{
			name:       "attachments use SendRawEmail",
			attachment: []email_dto.Attachment{{Filename: "report.txt", MIMEType: "text/plain", Content: []byte("data")}},
			wantAction: "SendRawEmail",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := newFakeSES(t, nil)
			err := fake.provider("default@example.com").Send(t.Context(), &email_dto.SendParams{
				To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B", Attachments: tc.attachment,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantAction, fake.last().Get("Action"))
		})
	}
}

func TestSESProvider_SendSenderSelection(t *testing.T) {
	t.Parallel()

	override := "override@example.org"
	attachment := []email_dto.Attachment{{Filename: "a.txt", MIMEType: "text/plain", Content: []byte("x")}}

	testCases := []struct {
		from        *string
		name        string
		wantSource  string
		attachments []email_dto.Attachment
	}{
		{name: "simple path uses default sender", wantSource: "default@example.com"},
		{name: "simple path uses params.From", from: &override, wantSource: override},
		{name: "raw path uses default sender", attachments: attachment, wantSource: "default@example.com"},
		{name: "raw path uses params.From", from: &override, attachments: attachment, wantSource: override},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := newFakeSES(t, nil)
			err := fake.provider("default@example.com").Send(t.Context(), &email_dto.SendParams{
				From: tc.from, To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B", Attachments: tc.attachments,
			})
			require.NoError(t, err)

			form := fake.last()
			assert.Equal(t, tc.wantSource, form.Get("Source"))
			if len(tc.attachments) > 0 {
				assert.Contains(t, rawMessage(t, form), "From: "+tc.wantSource+"\r\n")
			}
		})
	}
}

func TestSESProvider_SendRawEmailDestinationsIncludeAllRecipients(t *testing.T) {
	t.Parallel()

	fake := newFakeSES(t, nil)
	err := fake.provider("default@example.com").Send(t.Context(), &email_dto.SendParams{
		To:          []string{"to@example.com"},
		Cc:          []string{"cc@example.com"},
		Bcc:         []string{"bcc@example.com"},
		Subject:     "With attachment",
		BodyPlain:   "see attached",
		Attachments: []email_dto.Attachment{{Filename: "report.txt", MIMEType: "text/plain", Content: []byte("data")}},
	})
	require.NoError(t, err)

	form := fake.last()
	assert.Equal(t, "SendRawEmail", form.Get("Action"))
	assert.Equal(t, []string{"to@example.com", "cc@example.com", "bcc@example.com"}, []string{
		form.Get("Destinations.member.1"),
		form.Get("Destinations.member.2"),
		form.Get("Destinations.member.3"),
	})

	raw := rawMessage(t, form)
	assert.Contains(t, raw, "To: to@example.com\r\n")
	assert.Contains(t, raw, "Cc: cc@example.com\r\n")
	assert.NotContains(t, raw, "Bcc:")
	assert.NotContains(t, raw, "bcc@example.com")
	assert.Contains(t, raw, "Content-Disposition: attachment; filename=report.txt")
}

func TestSESProvider_SendValidation(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantErr error
		params  *email_dto.SendParams
		name    string
	}{
		{
			name:    "no recipients",
			params:  &email_dto.SendParams{Subject: "S", BodyPlain: "B"},
			wantErr: email_domain.ErrRecipientRequired,
		},
		{
			name:    "no body",
			params:  &email_dto.SendParams{To: []string{"to@example.com"}, Subject: "S"},
			wantErr: email_domain.ErrBodyRequired,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := newFakeSES(t, nil)
			err := fake.provider("default@example.com").Send(t.Context(), tc.params)
			require.ErrorIs(t, err, tc.wantErr)
			assert.Empty(t, fake.all(), "an invalid email must not reach SES")
		})
	}
}

func TestSESProvider_SendRateLimiterError(t *testing.T) {
	t.Parallel()

	fake := newFakeSES(t, nil)
	provider := fake.provider("default@example.com")
	provider.rateLimiter = email_domain.ApplyProviderOptions(
		email_domain.ProviderRateLimitConfig{CallsPerSecond: defaultCallsPerSecond, Burst: defaultBurst},
		email_domain.WithRateLimit(0.001, 1),
	)
	params := &email_dto.SendParams{To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B"}

	require.NoError(t, provider.Send(t.Context(), params), "the first call uses the single burst token")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := provider.Send(ctx, params)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rate limiter wait failed")
	assert.Len(t, fake.all(), 1, "a rate-limited email must not reach SES")
}

func TestSESProvider_SendSurfacesSESErrors(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		wantPrefix  string
		attachments []email_dto.Attachment
	}{
		{name: "simple send", wantPrefix: "failed to send email via SES"},
		{
			name:        "raw send",
			attachments: []email_dto.Attachment{{Filename: "a.txt", MIMEType: "text/plain", Content: []byte("x")}},
			wantPrefix:  "failed to send raw email via SES",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := newFakeSES(t, func(url.Values) bool { return true })
			err := fake.provider("default@example.com").Send(t.Context(), &email_dto.SendParams{
				To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B", Attachments: tc.attachments,
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantPrefix)
			assert.Contains(t, err.Error(), "MessageRejected")
		})
	}
}

func TestSESProvider_SendRawEmailRejectsInvalidAddress(t *testing.T) {
	t.Parallel()

	fake := newFakeSES(t, nil)
	err := fake.provider("default@example.com").Send(t.Context(), &email_dto.SendParams{
		To: []string{"not an address"}, Subject: "S", BodyPlain: "B",
		Attachments: []email_dto.Attachment{{Filename: "a.txt", MIMEType: "text/plain", Content: []byte("x")}},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to build raw email message")
	assert.Empty(t, fake.all())
}

func TestSESProvider_SendBulk(t *testing.T) {
	t.Parallel()

	newEmail := func(subject string) *email_dto.SendParams {
		return &email_dto.SendParams{To: []string{"to@example.com"}, Subject: subject, BodyPlain: "B"}
	}

	t.Run("empty batch sends nothing", func(t *testing.T) {
		t.Parallel()

		fake := newFakeSES(t, nil)
		require.NoError(t, fake.provider("default@example.com").SendBulk(t.Context(), nil))
		assert.Empty(t, fake.all())
	})

	t.Run("all succeed", func(t *testing.T) {
		t.Parallel()

		fake := newFakeSES(t, nil)
		err := fake.provider("default@example.com").SendBulk(t.Context(),
			[]*email_dto.SendParams{newEmail("one"), newEmail("two"), newEmail("three")})
		require.NoError(t, err)

		requests := fake.all()
		require.Len(t, requests, 3, "SES has no native bulk API, so each email is sent individually")
		for i, subject := range []string{"one", "two", "three"} {
			assert.Equal(t, subject, requests[i].Get("Message.Subject.Data"))
		}
	})

	t.Run("partial failure is collected and the rest still send", func(t *testing.T) {
		t.Parallel()

		fake := newFakeSES(t, func(form url.Values) bool { return form.Get("Message.Subject.Data") == "fail" })
		invalid := &email_dto.SendParams{Subject: "no recipients", BodyPlain: "B"}
		err := fake.provider("default@example.com").SendBulk(t.Context(),
			[]*email_dto.SendParams{newEmail("ok-1"), newEmail("fail"), invalid, newEmail("ok-2")})
		require.Error(t, err)

		var multiError *email_domain.MultiError
		require.ErrorAs(t, err, &multiError)
		require.Equal(t, 2, multiError.Count())
		assert.Equal(t, "fail", multiError.Errors[0].Email.Subject)
		assert.Contains(t, multiError.Errors[0].Error.Error(), "MessageRejected")
		assert.Equal(t, 1, multiError.Errors[0].Attempt)
		assert.False(t, multiError.Errors[0].LastAttempt.IsZero())
		assert.Equal(t, "no recipients", multiError.Errors[1].Email.Subject)
		require.ErrorIs(t, multiError.Errors[1].Error, email_domain.ErrRecipientRequired)

		assert.Len(t, fake.all(), 3, "the invalid email is skipped, every other email is attempted")
	})
}

func TestSESProvider_CloseAndSupportsBulkSending(t *testing.T) {
	t.Parallel()

	provider := &SESProvider{}
	require.NoError(t, provider.Close(t.Context()))
	assert.False(t, provider.SupportsBulkSending())
}

func TestNewSESProvider_RequiresFromEmail(t *testing.T) {
	isolateAWSEnvironment(t)

	provider, err := NewSESProvider(t.Context(), SESProviderArgs{Region: "eu-west-1"})
	require.Error(t, err)
	assert.Nil(t, provider)
	assert.Contains(t, err.Error(), "fromEmail cannot be empty")
}

func TestNewSESProvider_UsesArgsForRegionCredentialsAndEndpoint(t *testing.T) {
	isolateAWSEnvironment(t)

	fake := newFakeSES(t, nil)
	port, err := NewSESProvider(t.Context(), SESProviderArgs{
		Region:           "eu-west-2",
		FromEmail:        "default@example.com",
		AWSKey:           "AKIDEXAMPLE",
		AWSSecret:        "not-a-real-secret",
		AWSLocalEndpoint: fake.server.URL,
	})
	require.NoError(t, err)
	assert.Empty(t, fake.all(), "constructing the provider must not call SES")

	provider, ok := port.(*SESProvider)
	require.True(t, ok)
	assert.Equal(t, "default@example.com", provider.fromEmail)
	assert.NotNil(t, provider.rateLimiter)
	assert.Equal(t, "eu-west-2", provider.client.Options().Region)

	require.NoError(t, provider.Send(t.Context(), &email_dto.SendParams{
		To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B",
	}))
	require.Len(t, fake.all(), 1, "the local endpoint receives the request")
	assert.Equal(t, "default@example.com", fake.last().Get("Source"))

	fake.mu.Lock()
	authorization := fake.auth[0]
	fake.mu.Unlock()
	assert.Contains(t, authorization, "Credential=AKIDEXAMPLE/", "static credentials sign the request")
	assert.Contains(t, authorization, "/eu-west-2/ses/aws4_request")
}

func TestNewSESProvider_WithoutEndpointOrCredentials(t *testing.T) {
	isolateAWSEnvironment(t)

	port, err := NewSESProvider(t.Context(), SESProviderArgs{
		Region:    "us-east-1",
		FromEmail: "default@example.com",
		AWSKey:    "AKIDEXAMPLE",
	})
	require.NoError(t, err, "a key without a secret falls back to the default credential chain, which is resolved lazily")

	provider, ok := port.(*SESProvider)
	require.True(t, ok)
	assert.Equal(t, "us-east-1", provider.client.Options().Region)
	assert.Nil(t, provider.client.Options().BaseEndpoint, "no local endpoint means the default AWS endpoint")
}

func TestNewSESProvider_AppliesRateLimitOptions(t *testing.T) {
	isolateAWSEnvironment(t)

	fake := newFakeSES(t, nil)
	port, err := NewSESProvider(t.Context(), SESProviderArgs{
		Region:           "eu-west-1",
		FromEmail:        "default@example.com",
		AWSKey:           "AKIDEXAMPLE",
		AWSSecret:        "not-a-real-secret",
		AWSLocalEndpoint: fake.server.URL,
	}, email_domain.WithRateLimit(0.001, 1))
	require.NoError(t, err)

	params := &email_dto.SendParams{To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B"}
	require.NoError(t, port.Send(t.Context(), params))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = port.Send(ctx, params)
	require.Error(t, err, "the configured limit of one burst token blocks the second send")
	assert.Contains(t, err.Error(), "rate limiter wait failed")
}

func TestSESProvider_SendRawEmailDoesNotChangeCallerParams(t *testing.T) {
	t.Parallel()

	fake := newFakeSES(t, nil)
	params := &email_dto.SendParams{
		To: []string{"to@example.com"}, Subject: "S", BodyPlain: "B",
		Attachments: []email_dto.Attachment{{Filename: "a.txt", MIMEType: "text/plain", Content: []byte("x")}},
	}
	require.NoError(t, fake.provider("default@example.com").Send(t.Context(), params))
	assert.Nil(t, params.From)
}
