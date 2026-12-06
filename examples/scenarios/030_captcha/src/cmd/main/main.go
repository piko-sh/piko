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

package main

import (
	"crypto/rand"
	"os"

	_ "testmodule/dist"

	"piko.sh/piko"
	"piko.sh/piko/wdk/captcha/captcha_provider_hcaptcha"
	"piko.sh/piko/wdk/captcha/captcha_provider_hmac_challenge"
	"piko.sh/piko/wdk/captcha/captcha_provider_recaptcha_v3"
	"piko.sh/piko/wdk/captcha/captcha_provider_turnstile"
	"piko.sh/piko/wdk/logger"
)

// main runs the CAPTCHA example server with its configured providers.
//
// Panics if creating the secret, setting up a CAPTCHA provider or running the server
// fails.
func main() {
	command := piko.RunModeDev
	if len(os.Args) > 1 {
		command = os.Args[1]
	}

	logger.AddPrettyOutput()

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		panic(err)
	}

	hmacProvider, err := captcha_provider_hmac_challenge.NewProvider(captcha_provider_hmac_challenge.Config{
		Secret: secret,
	})
	if err != nil {
		panic(err)
	}

	turnstilePassProvider, err := captcha_provider_turnstile.NewProvider(captcha_provider_turnstile.Config{
		SiteKey:   "1x00000000000000000000AA",
		SecretKey: "1x0000000000000000000000000000000AA",
	})
	if err != nil {
		panic(err)
	}

	turnstileFailProvider, err := captcha_provider_turnstile.NewProvider(captcha_provider_turnstile.Config{
		SiteKey:   "2x00000000000000000000AB",
		SecretKey: "2x0000000000000000000000000000000AB",
	})
	if err != nil {
		panic(err)
	}

	recaptchaPassProvider, err := captcha_provider_recaptcha_v3.NewProvider(captcha_provider_recaptcha_v3.Config{
		TestKeyScore: new(0.9),
		SiteKey:      "6LeIxAcTAAAAAJcZVRqyHh71UMIEGNQ_MXjiZKhI",
		SecretKey:    "6LeIxAcTAAAAAGG-vFI1TnRWxMZNFuojJ4WifJWe",
	})
	if err != nil {
		panic(err)
	}

	hcaptchaPassProvider, err := captcha_provider_hcaptcha.NewProvider(captcha_provider_hcaptcha.Config{
		SiteKey:   "10000000-ffff-ffff-ffff-000000000001",
		SecretKey: "0x0000000000000000000000000000000000000000",
	})
	if err != nil {
		panic(err)
	}

	hcaptchaFailProvider, err := captcha_provider_hcaptcha.NewProvider(captcha_provider_hcaptcha.Config{
		SiteKey:   "20000000-ffff-ffff-ffff-000000000002",
		SecretKey: "0x0000000000000000000000000000000000000000",
	})
	if err != nil {
		panic(err)
	}

	server := piko.New(
		piko.WithCSSReset(piko.WithCSSResetComplete()),
		piko.WithWebsiteConfig(piko.WebsiteConfig{
			Fonts: []piko.FontDefinition{
				{Type: "google", URL: "https://fonts.googleapis.com/css2?family=DynaPuff:wght@400..700&display=swap"},
				{Type: "google", URL: "https://fonts.googleapis.com/css2?family=Figtree:ital,wght@0,300..900;1,300..900&display=swap"},
				{Type: "google", URL: "https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;600&display=swap"},
			},
		}),
		piko.WithDevWidget(),
		piko.WithDevHotreload(),
		piko.WithMonitoring(),
		piko.WithCaptchaProvider("hmac_challenge", hmacProvider),
		piko.WithCaptchaProvider("turnstile_pass", turnstilePassProvider),
		piko.WithCaptchaProvider("turnstile_fail", turnstileFailProvider),
		piko.WithCaptchaProvider("recaptcha_pass", recaptchaPassProvider),
		piko.WithCaptchaProvider("hcaptcha_pass", hcaptchaPassProvider),
		piko.WithCaptchaProvider("hcaptcha_fail", hcaptchaFailProvider),
		piko.WithDefaultCaptchaProvider("hmac_challenge"),
	)
	if err := server.Run(command); err != nil {
		panic(err)
	}
}
