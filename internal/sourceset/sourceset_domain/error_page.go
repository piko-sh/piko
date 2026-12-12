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

package sourceset_domain

import (
	"strings"
)

const (
	// minHTTPStatusCode is the lowest status code an error page may name.
	minHTTPStatusCode = 100

	// maxHTTPStatusCode is the highest status code an error page may name.
	maxHTTPStatusCode = 599

	// statusCodeDigits is how many digits an error page's status code has.
	statusCodeDigits = 3

	// decimalBase is the radix status codes are written in.
	decimalBase = 10

	// pkFileExtension is the file extension of an error page.
	pkFileExtension = ".pk"
)

// errorPage describes the error page a filename names.
type errorPage struct {
	// StatusCode is the exact status code, for example 404, or zero for ranges and the
	// catch-all.
	StatusCode int

	// RangeMin is the lower bound of a range page such as !400-499.pk, or zero otherwise.
	RangeMin int

	// RangeMax is the upper bound of a range page, or zero otherwise.
	RangeMax int

	// IsErrorPage is true when the filename follows the error page convention.
	IsErrorPage bool

	// IsCatchAll is true for !error.pk, which handles every status code.
	IsCatchAll bool
}

// parseErrorPage recognises exact (!NNN.pk), range (!NNN-NNN.pk) and catch-all
// (!error.pk) filenames.
//
// Extension matching ignores case. Each code must be three ASCII digits from 100 through
// 599, and a range must be in ascending order or have equal endpoints.
//
// Takes filename (string) which is the base filename, for example "!404.pk".
//
// Returns errorPage which describes the page, or the zero value when the filename is not
// an error page.
func parseErrorPage(filename string) errorPage {
	if len(filename) < len(pkFileExtension) || !strings.EqualFold(filename[len(filename)-len(pkFileExtension):], pkFileExtension) {
		return errorPage{}
	}
	codeString, ok := strings.CutPrefix(filename[:len(filename)-len(pkFileExtension)], "!")
	if !ok {
		return errorPage{}
	}

	if codeString == "error" {
		return errorPage{IsErrorPage: true, StatusCode: 0, RangeMin: 0, RangeMax: 0, IsCatchAll: true}
	}

	if minString, maxString, isRange := strings.Cut(codeString, "-"); isRange {
		minCode, minOK := parseStatusCode(minString)
		maxCode, maxOK := parseStatusCode(maxString)
		if minOK && maxOK && minCode <= maxCode {
			return errorPage{IsErrorPage: true, StatusCode: 0, RangeMin: minCode, RangeMax: maxCode, IsCatchAll: false}
		}
		return errorPage{}
	}

	code, ok := parseStatusCode(codeString)
	if !ok {
		return errorPage{}
	}
	return errorPage{IsErrorPage: true, StatusCode: code, RangeMin: 0, RangeMax: 0, IsCatchAll: false}
}

// parseStatusCode reads a status code written as exactly three ASCII digits.
//
// Takes text (string) which is the code text.
//
// Returns int which is the code.
// Returns bool which is false unless the text is three digits naming a valid code.
func parseStatusCode(text string) (int, bool) {
	if len(text) != statusCodeDigits {
		return 0, false
	}
	code := 0
	for index := range len(text) {
		digit := text[index]
		if digit < '0' || digit > '9' {
			return 0, false
		}
		code = code*decimalBase + int(digit-'0')
	}
	return code, validStatusCode(code)
}

// validStatusCode reports whether code is an HTTP status code an error page may name.
//
// Takes code (int) which is the code to check.
//
// Returns bool which is true for 100-599.
func validStatusCode(code int) bool {
	return code >= minHTTPStatusCode && code <= maxHTTPStatusCode
}
