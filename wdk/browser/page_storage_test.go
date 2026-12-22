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

package browser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp"
)

func TestPage_ReadsAndWritesLocalStorage(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")
	page.ClearLocalStorage()

	assert.False(t, page.HasLocalStorageItem("theme"))
	assert.Empty(t, page.GetLocalStorageItem("theme"))

	page.SetLocalStorageItem("theme", "dark").SetLocalStorageItem("lang", "en-GB")
	assert.True(t, page.HasLocalStorageItem("theme"))
	assert.Equal(t, "dark", page.GetLocalStorageItem("theme"))
	assert.Equal(t, map[string]string{"theme": "dark", "lang": "en-GB"}, page.GetAllLocalStorage())

	page.RemoveLocalStorageItem("theme")
	assert.False(t, page.HasLocalStorageItem("theme"))

	page.ClearLocalStorage()
	assert.Empty(t, page.GetAllLocalStorage())
}

func TestPage_ReadsAndWritesSessionStorage(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")
	page.ClearSessionStorage()

	assert.False(t, page.HasSessionStorageItem("step"))
	assert.Empty(t, page.GetSessionStorageItem("step"))

	page.SetSessionStorageItem("step", "2")
	assert.True(t, page.HasSessionStorageItem("step"))
	assert.Equal(t, "2", page.GetSessionStorageItem("step"))
	assert.Equal(t, map[string]string{"step": "2"}, page.GetAllSessionStorage())

	page.RemoveSessionStorageItem("step")
	assert.False(t, page.HasSessionStorageItem("step"))

	page.SetSessionStorageItem("other", "value").ClearSessionStorage()
	assert.Empty(t, page.GetAllSessionStorage())
}

func TestPage_ReadsAndWritesCookies(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")
	page.ClearCookies()

	assert.Nil(t, page.GetCookie("session"))
	assert.False(t, page.HasCookie("session"))

	page.SetCookie("session", "abc123", nil)
	page.SetCookie("prefs", "compact", &browser_provider_chromedp.CookieOptions{Path: "/", SameSite: "Lax"})

	cookie := page.GetCookie("session")
	require.NotNil(t, cookie)
	assert.Equal(t, "abc123", cookie.Value)
	assert.Equal(t, "abc123", page.GetCookieValue("session"))
	assert.True(t, page.HasCookie("prefs"))
	assert.Len(t, page.GetAllCookies(), 2)

	page.DeleteCookie("session")
	assert.False(t, page.HasCookie("session"))

	page.ClearCookies()
	assert.Empty(t, page.GetAllCookies())
}

func TestPage_StorageReportsFailuresOnAClosedTab(t *testing.T) {
	t.Parallel()

	page := closedTestPage(t)

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "GetLocalStorageItem", want: `GetLocalStorageItem("k") failed`, action: func() { page.GetLocalStorageItem("k") }},
		{name: "HasLocalStorageItem", want: `HasLocalStorageItem("k") failed`, action: func() { page.HasLocalStorageItem("k") }},
		{name: "SetLocalStorageItem", want: `SetLocalStorageItem("k", "v") failed`, action: func() { page.SetLocalStorageItem("k", "v") }},
		{name: "RemoveLocalStorageItem", want: `RemoveLocalStorageItem("k") failed`, action: func() { page.RemoveLocalStorageItem("k") }},
		{name: "ClearLocalStorage", want: "ClearLocalStorage() failed", action: func() { page.ClearLocalStorage() }},
		{name: "GetAllLocalStorage", want: "GetAllLocalStorage() failed", action: func() { page.GetAllLocalStorage() }},
		{name: "GetSessionStorageItem", want: `GetSessionStorageItem("k") failed`, action: func() { page.GetSessionStorageItem("k") }},
		{name: "HasSessionStorageItem", want: `HasSessionStorageItem("k") failed`, action: func() { page.HasSessionStorageItem("k") }},
		{name: "SetSessionStorageItem", want: `SetSessionStorageItem("k", "v") failed`, action: func() { page.SetSessionStorageItem("k", "v") }},
		{name: "RemoveSessionStorageItem", want: `RemoveSessionStorageItem("k") failed`, action: func() { page.RemoveSessionStorageItem("k") }},
		{name: "ClearSessionStorage", want: "ClearSessionStorage() failed", action: func() { page.ClearSessionStorage() }},
		{name: "GetAllSessionStorage", want: "GetAllSessionStorage() failed", action: func() { page.GetAllSessionStorage() }},
		{name: "GetCookie", want: `GetCookie("c") failed`, action: func() { page.GetCookie("c") }},
		{name: "GetCookieValue", want: `GetCookieValue("c") failed`, action: func() { page.GetCookieValue("c") }},
		{name: "HasCookie", want: `HasCookie("c") failed`, action: func() { page.HasCookie("c") }},
		{name: "GetAllCookies", want: "GetAllCookies() failed", action: func() { page.GetAllCookies() }},
		{name: "SetCookie", want: `SetCookie("c", "v") failed`, action: func() { page.SetCookie("c", "v", nil) }},
		{name: "DeleteCookie", want: `DeleteCookie("c") failed`, action: func() { page.DeleteCookie("c") }},
		{name: "ClearCookies", want: "ClearCookies() failed", action: func() { page.ClearCookies() }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, page, testCase.want, testCase.action)
		})
	}
}
