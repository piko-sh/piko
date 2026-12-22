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
)

func TestPage_ClicksAndHovers(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	page.Click("#enabled-button")
	page.WaitForText("#enabled-button", "clicked")

	page.DoubleClick("#double")
	page.WaitForText("#double", "double")

	page.RightClick("#context")
	page.WaitForText("#context", "context")

	page.Hover("#hover")
	page.WaitForText("#hover", "hovered")
}

func TestPage_FillsAndSubmitsForms(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	page.Fill("#name", "Ada")
	page.Assert("#name").HasValue("Ada")

	page.Clear("#name")
	page.Assert("#name").HasValue("")

	page.Check("#agree")
	page.Assert("#agree").IsChecked()
	page.Uncheck("#agree")
	page.Assert("#agree").IsUnchecked()

	page.Focus("#name")
	page.Assert("#name").IsFocused()
	page.Blur("#name")

	page.SetFiles("#upload", "second.html")
	assert.InDelta(t, 1, page.EvalReturn(`document.getElementById("upload").files.length`), 0)

	page.Fill("#name", "Grace")
	page.Submit("#form")
	page.WaitFor("#second")
	assert.Contains(t, page.URL(), "name=Grace")
}

func TestPage_ScrollsAnElement(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	page.Scroll("#scroller", 120)

	assert.InDelta(t, 120, page.EvalReturn(`document.getElementById("scroller").scrollTop`), 1)
}

func TestPage_TypesAndPressesKeys(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	page.Focus("#text")
	page.Press("a", "b")
	page.Type("c")
	page.PressAndHold("Shift").Release("Shift")

	assert.Equal(t, "abchello world", page.EvalReturn(`document.getElementById("text").value`))
	assert.Contains(t, page.EvalReturn(`document.getElementById("keys").textContent`), "Shift;")
}

func TestPage_MovesTheCursorAndSelection(t *testing.T) {
	t.Parallel()

	page := newTestPage(t)
	page.Navigate("/index.html")

	page.SetCursor("#text", 5)
	assert.Equal(t, 5, page.GetCursorOffset("#text"))

	page.Select("#text", 0, 5)
	start, end := page.GetSelectionRange("#text")
	assert.Equal(t, 0, start)
	assert.Equal(t, 5, end)

	page.SelectAll("#editable")
	assert.Equal(t, "abcdef", page.EvalReturn(`window.getSelection().toString()`))

	page.CollapseToStart()
	assert.Equal(t, "", page.EvalReturn(`window.getSelection().toString()`))

	page.SelectAll("#editable").CollapseToEnd()
	assert.Equal(t, "", page.EvalReturn(`window.getSelection().toString()`))

	page.PlaceCursorInElement("#editable", "#child")
	assert.Equal(t, "child", page.EvalReturn(`window.getSelection().anchorNode.parentElement.id`))
}

func TestPage_InteractionsReportFailuresOnAClosedTab(t *testing.T) {
	t.Parallel()

	page := closedTestPage(t)

	testCases := []struct {
		action func()
		name   string
		want   string
	}{
		{name: "Click", want: `Click("#a") failed`, action: func() { page.Click("#a") }},
		{name: "DoubleClick", want: `DoubleClick("#a") failed`, action: func() { page.DoubleClick("#a") }},
		{name: "Hover", want: `Hover("#a") failed`, action: func() { page.Hover("#a") }},
		{name: "RightClick", want: `RightClick("#a") failed`, action: func() { page.RightClick("#a") }},
		{name: "Fill", want: `Fill("#a", "x") failed`, action: func() { page.Fill("#a", "x") }},
		{name: "Clear", want: `Clear("#a") failed`, action: func() { page.Clear("#a") }},
		{name: "Submit", want: `Submit("#a") failed`, action: func() { page.Submit("#a") }},
		{name: "Check", want: `Check("#a") failed`, action: func() { page.Check("#a") }},
		{name: "Uncheck", want: `Uncheck("#a") failed`, action: func() { page.Uncheck("#a") }},
		{name: "Focus", want: `Focus("#a") failed`, action: func() { page.Focus("#a") }},
		{name: "Blur", want: `Blur("#a") failed`, action: func() { page.Blur("#a") }},
		{name: "SetFiles", want: `SetFiles("#a") failed`, action: func() { page.SetFiles("#a", "missing.txt") }},
		{name: "Scroll", want: `Scroll("#a", 1) failed`, action: func() { page.Scroll("#a", 1) }},
		{name: "Press", want: `Press("a") failed`, action: func() { page.Press("a") }},
		{name: "Type", want: `Type("a") failed`, action: func() { page.Type("a") }},
		{name: "PressAndHold", want: `PressAndHold("Shift") failed`, action: func() { page.PressAndHold("Shift") }},
		{name: "Release", want: `Release("Shift") failed`, action: func() { page.Release("Shift") }},
		{name: "SetCursor", want: `SetCursor("#a", 1) failed`, action: func() { page.SetCursor("#a", 1) }},
		{name: "Select", want: `Select("#a", 0, 1) failed`, action: func() { page.Select("#a", 0, 1) }},
		{name: "SelectAll", want: `SelectAll("#a") failed`, action: func() { page.SelectAll("#a") }},
		{name: "CollapseToStart", want: "CollapseToStart() failed", action: func() { page.CollapseToStart() }},
		{name: "CollapseToEnd", want: "CollapseToEnd() failed", action: func() { page.CollapseToEnd() }},
		{name: "PlaceCursorInElement", want: `PlaceCursorInElement("#a", "#b") failed`, action: func() { page.PlaceCursorInElement("#a", "#b") }},
		{name: "GetCursorOffset", want: `GetCursorOffset("#a") failed`, action: func() { page.GetCursorOffset("#a") }},
		{name: "GetSelectionRange", want: `GetSelectionRange("#a") failed`, action: func() { page.GetSelectionRange("#a") }},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requireFailure(t, page, testCase.want, testCase.action)
		})
	}
}
