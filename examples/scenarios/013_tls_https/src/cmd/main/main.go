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
	"os"

	_ "testmodule/dist"

	"piko.sh/piko"
	"piko.sh/piko/wdk/logger"
)

const (
	// httpsPort is the port the HTTPS server listens on when PIKO_PORT is not set.
	httpsPort = 1443

	// redirectHTTPPort is the plain HTTP port that redirects to the HTTPS server.
	redirectHTTPPort = 8080
)

func main() {
	command := piko.RunModeDev
	if len(os.Args) > 1 {
		command = os.Args[1]
	}

	logger.AddPrettyOutput()

	tlsOptions := []piko.TLSOption{
		piko.WithTLSCertFile("cert.pem"),
		piko.WithTLSKeyFile("key.pem"),
	}
	options := []piko.Option{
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
	}

	// An explicit port overrides PIKO_PORT. Leave both ports unset when a process manager
	// chooses the HTTPS port so parallel servers do not share the redirect port.
	if os.Getenv("PIKO_PORT") == "" {
		options = append(options, piko.WithPort(httpsPort))
		tlsOptions = append(tlsOptions, piko.WithTLSRedirectHTTP(redirectHTTPPort))
	}
	options = append(options, piko.WithTLS(tlsOptions...))

	ssr := piko.New(options...)
	if err := ssr.Run(command); err != nil {
		panic(err)
	}
}
