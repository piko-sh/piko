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

package browser_provider_chromedp

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/safedisk"
)

func createTempTestFile(name, content string) (*os.File, error) {
	f, err := os.CreateTemp("", name)
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, err
	}
	return f, nil
}

func removeTempFile(path string) error {
	return os.Remove(path)
}

func TestClickInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("click button in shadow DOM", func(t *testing.T) {

			err := Click(ctx, "#host >>> #shadow-btn")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "clicked"))
		})

		t.Run("click nonexistent element in shadow DOM", func(t *testing.T) {
			err := Click(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestDoubleClickInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("double-click button in shadow DOM", func(t *testing.T) {
			err := DoubleClick(ctx, "#host >>> #shadow-dblclick-btn")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "double-clicked"))
		})

		t.Run("double-click nonexistent element", func(t *testing.T) {
			err := DoubleClick(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestRightClickInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("right-click button in shadow DOM", func(t *testing.T) {
			err := RightClick(ctx, "#host >>> #shadow-rightclick-btn")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "right-clicked"))
		})

		t.Run("right-click nonexistent element", func(t *testing.T) {
			err := RightClick(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestHoverInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("hover over element in shadow DOM", func(t *testing.T) {
			err := Hover(ctx, "#host >>> #shadow-hover-target")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "hovered"))
		})

		t.Run("hover nonexistent element", func(t *testing.T) {
			err := Hover(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestFillInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("fill input in shadow DOM", func(t *testing.T) {
			err := Fill(ctx, "#host >>> #shadow-input", "test value")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "input:test value"))
		})

		t.Run("fill nonexistent element", func(t *testing.T) {
			err := Fill(ctx, "#host >>> #nonexistent", "value")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestClearInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("clear input in shadow DOM", func(t *testing.T) {

			err := Fill(ctx, "#host >>> #shadow-input", "initial value")
			require.NoError(t, err)

			time.Sleep(100 * time.Millisecond)

			err = Clear(ctx, "#host >>> #shadow-input")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "input:"))
		})

		t.Run("clear nonexistent element", func(t *testing.T) {
			err := Clear(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestCheckInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("check checkbox in shadow DOM", func(t *testing.T) {
			err := Check(ctx, "#host >>> #shadow-checkbox")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "checkbox:true"))
		})

		t.Run("check already checked checkbox", func(t *testing.T) {

			err := Check(ctx, "#host >>> #shadow-checkbox-checked")
			require.NoError(t, err)

		})

		t.Run("check nonexistent element", func(t *testing.T) {
			err := Check(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestUncheckInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("uncheck checkbox in shadow DOM", func(t *testing.T) {
			err := Uncheck(ctx, "#host >>> #shadow-checkbox-checked")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "checkbox-checked:false"))
		})

		t.Run("uncheck already unchecked checkbox", func(t *testing.T) {
			err := Uncheck(ctx, "#host >>> #shadow-checkbox")
			require.NoError(t, err)

		})

		t.Run("uncheck nonexistent element", func(t *testing.T) {
			err := Uncheck(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestFocusInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withExclusivePage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("focus input in shadow DOM", func(t *testing.T) {
			err := Focus(ctx, "#host >>> #shadow-focus-input")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "focused"))
		})

		t.Run("focus nonexistent element", func(t *testing.T) {
			err := Focus(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestBlurInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withExclusivePage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("blur input in shadow DOM", func(t *testing.T) {

			err := Focus(ctx, "#host >>> #shadow-focus-input")
			require.NoError(t, err)

			time.Sleep(100 * time.Millisecond)

			err = Blur(ctx, "#host >>> #shadow-focus-input")
			require.NoError(t, err)

			assert.NoError(t, CheckText(newActionContext(page), "#result", "blurred"))
		})

		t.Run("blur nonexistent element", func(t *testing.T) {
			err := Blur(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestSubmitInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("submit form in shadow DOM succeeds", func(t *testing.T) {

			err := Submit(ctx, "#host >>> #shadow-form")
			require.NoError(t, err)

		})

		t.Run("submit nonexistent form", func(t *testing.T) {
			err := Submit(ctx, "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestShadowDOMWithInvalidHost(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("click with invalid host", func(t *testing.T) {
			err := Click(ctx, "#invalid-host >>> #shadow-btn")
			assert.Error(t, err, "expected error for invalid host")
		})

		t.Run("fill with invalid host", func(t *testing.T) {
			err := Fill(ctx, "#invalid-host >>> #shadow-input", "test")
			assert.Error(t, err, "expected error for invalid host")
		})

		t.Run("hover with invalid host", func(t *testing.T) {
			err := Hover(ctx, "#invalid-host >>> #shadow-hover-target")
			assert.Error(t, err, "expected error for invalid host")
		})
	})
}

func TestGetElementTextInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("get text from shadow DOM", func(t *testing.T) {
			text := eventuallyElementText(t, page, "#host >>> #inner")
			assert.Equal(t, "Shadow Content", text)
		})

		t.Run("get text from nonexistent element", func(t *testing.T) {
			text, err := GetElementText(page.Ctx(), "#host >>> #nonexistent")

			require.NoError(t, err)
			assert.Equal(t, "", text)
		})
	})
}

func TestGetElementAttributeInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("get existing attribute", func(t *testing.T) {
			attr, err := GetElementAttribute(page.Ctx(), "#host >>> #inner", "id")
			require.NoError(t, err)
			require.NotNil(t, attr, "expected attribute to exist")
			assert.Equal(t, "inner", *attr)
		})

		t.Run("get nonexistent attribute", func(t *testing.T) {
			attr, err := GetElementAttribute(page.Ctx(), "#host >>> #inner", "nonexistent")
			require.NoError(t, err)
			assert.Nil(t, attr)
		})

		t.Run("get attribute from nonexistent element", func(t *testing.T) {
			attr, err := GetElementAttribute(page.Ctx(), "#host >>> #nonexistent", "id")
			require.NoError(t, err)
			assert.Nil(t, attr)
		})
	})
}

func TestGetElementHTMLInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("get HTML from shadow DOM", func(t *testing.T) {
			html, err := GetElementHTML(page.Ctx(), "#host >>> #inner")
			require.NoError(t, err)
			assert.NotEmpty(t, html, "expected non-empty HTML")

			assert.Contains(t, html, "Shadow Content")
		})

		t.Run("get HTML from nonexistent element", func(t *testing.T) {
			html, err := GetElementHTML(page.Ctx(), "#host >>> #nonexistent")
			require.NoError(t, err)
			assert.Equal(t, "", html)
		})
	})
}

func TestGetElementValueInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("get value after fill", func(t *testing.T) {

			err := Fill(ctx, "#host >>> #shadow-input", "test value")
			require.NoError(t, err)

			time.Sleep(100 * time.Millisecond)

			value := eventuallyElementValue(t, page, "#host >>> #shadow-input")
			assert.Equal(t, "test value", value)
		})

		t.Run("get value from nonexistent element", func(t *testing.T) {
			value := eventuallyElementValue(t, page, "#host >>> #nonexistent")
			assert.Equal(t, "", value)
		})
	})
}

func TestIsElementVisibleInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("visible element", func(t *testing.T) {
			visible, err := IsElementVisible(page.Ctx(), "#host >>> #inner")
			require.NoError(t, err)
			assert.True(t, visible, "expected element to be visible")
		})

		t.Run("nonexistent element", func(t *testing.T) {
			visible, err := IsElementVisible(page.Ctx(), "#host >>> #nonexistent")
			require.NoError(t, err)
			assert.False(t, visible, "expected nonexistent element to not be visible")
		})
	})
}

func TestIsElementCheckedInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("unchecked checkbox", func(t *testing.T) {
			checked, err := IsElementChecked(page.Ctx(), "#host >>> #shadow-checkbox")
			require.NoError(t, err)
			assert.False(t, checked, "expected checkbox to be unchecked")
		})

		t.Run("checked checkbox", func(t *testing.T) {
			checked, err := IsElementChecked(page.Ctx(), "#host >>> #shadow-checkbox-checked")
			require.NoError(t, err)
			assert.True(t, checked, "expected checkbox to be checked")
		})

		t.Run("nonexistent element returns error", func(t *testing.T) {
			_, err := IsElementChecked(page.Ctx(), "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestIsElementEnabledInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("enabled element", func(t *testing.T) {
			enabled, err := IsElementEnabled(page.Ctx(), "#host >>> #shadow-input")
			require.NoError(t, err)
			assert.True(t, enabled, "expected element to be enabled")
		})

		t.Run("nonexistent element returns error", func(t *testing.T) {
			_, err := IsElementEnabled(page.Ctx(), "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestScrollIntoViewInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("scroll to shadow element", func(t *testing.T) {
			err := ScrollIntoView(page.Ctx(), "#host >>> #inner")
			require.NoError(t, err)

		})

		t.Run("scroll to nonexistent element", func(t *testing.T) {
			err := ScrollIntoView(page.Ctx(), "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestGetAllAttributesInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("get all attributes", func(t *testing.T) {
			attrs, err := GetAllAttributes(page.Ctx(), "#host >>> #inner")
			require.NoError(t, err)
			assert.Equal(t, "inner", attrs["id"])
		})

		t.Run("nonexistent element returns error", func(t *testing.T) {
			_, err := GetAllAttributes(page.Ctx(), "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestSetElementAttributeInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("set attribute", func(t *testing.T) {
			err := SetElementAttribute(page.Ctx(), "#host >>> #inner", "data-test", "test-value")
			require.NoError(t, err)

			attr, err := GetElementAttribute(page.Ctx(), "#host >>> #inner", "data-test")
			require.NoError(t, err)
			require.NotNil(t, attr, "expected attribute to be set")
			assert.Equal(t, "test-value", *attr)
		})

		t.Run("set attribute on nonexistent element", func(t *testing.T) {
			err := SetElementAttribute(page.Ctx(), "#host >>> #nonexistent", "data-test", "value")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestRemoveElementAttributeInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("remove attribute", func(t *testing.T) {

			err := SetElementAttribute(page.Ctx(), "#host >>> #inner", "data-remove", "to-remove")
			require.NoError(t, err)

			attr, err := GetElementAttribute(page.Ctx(), "#host >>> #inner", "data-remove")
			require.NoError(t, err)
			require.NotNil(t, attr, "expected attribute to exist before removal")

			err = RemoveElementAttribute(page.Ctx(), "#host >>> #inner", "data-remove")
			require.NoError(t, err)

			attr, err = GetElementAttribute(page.Ctx(), "#host >>> #inner", "data-remove")
			require.NoError(t, err)
			assert.Nil(t, attr)
		})

		t.Run("remove attribute from nonexistent element", func(t *testing.T) {
			err := RemoveElementAttribute(page.Ctx(), "#host >>> #nonexistent", "data-test")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestGetElementDimensionsInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("get dimensions", func(t *testing.T) {
			dims, err := GetElementDimensions(page.Ctx(), "#host >>> #inner")
			require.NoError(t, err)
			require.NotNil(t, dims, "expected dimensions, got nil")

			assert.Positive(t, dims.Width)
			assert.Positive(t, dims.Height)
		})

		t.Run("nonexistent element returns error", func(t *testing.T) {
			_, err := GetElementDimensions(page.Ctx(), "#host >>> #nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestEvalOnElementInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("eval on shadow element", func(t *testing.T) {
			result, err := EvalOnElement(page.Ctx(), "#host >>> #inner", "function() { return this.tagName; }")
			require.NoError(t, err)
			tagName, ok := result.(string)
			require.True(t, ok)
			assert.Equal(t, "SPAN", tagName)
		})

		t.Run("eval on nonexistent element returns nil", func(t *testing.T) {
			result, err := EvalOnElement(page.Ctx(), "#host >>> #nonexistent", "function() { return this.tagName; }")
			require.NoError(t, err)

			assert.Nil(t, result)
		})
	})
}

func TestFindElementsInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("find elements", func(t *testing.T) {

			nodes, err := FindElements(page.Ctx(), "#host >>> button")
			require.NoError(t, err)

			assert.GreaterOrEqual(t, len(nodes), 4)
		})

		t.Run("find no elements", func(t *testing.T) {
			nodes, err := FindElements(page.Ctx(), "#host >>> .nonexistent-class")
			require.NoError(t, err)
			assert.Len(t, nodes, 0)
		})
	})
}

func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(len(s) > 0 && len(substr) > 0 && findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestClickContenteditableInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMContenteditable)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		t.Run("click positions cursor in contenteditable", func(t *testing.T) {

			err := Click(ctx, "#host >>> #editor")
			require.NoError(t, err)

			time.Sleep(100 * time.Millisecond)

			text := eventuallyElementText(t, page, "#result")

			assert.NotEmpty(t, text, "expected cursor position to be reported after click")
			assert.Contains(t, text, "cursor:")
		})

		t.Run("type after click inserts at cursor position", func(t *testing.T) {

			err := Click(ctx, "#host >>> #editor")
			require.NoError(t, err)

			time.Sleep(100 * time.Millisecond)

			err = Type(ctx, "TEST")
			require.NoError(t, err)

			time.Sleep(100 * time.Millisecond)

			text := eventuallyElementText(t, page, "#result")

			assert.Contains(t, text, "content:")
			assert.Contains(t, text, "TEST")
		})
	})
}

func TestHasShadowRoot(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("element with shadow root", func(t *testing.T) {
			hasShadow, err := HasShadowRoot(page.Ctx(), "#host")
			require.NoError(t, err)
			assert.True(t, hasShadow, "expected element to have shadow root")
		})

		t.Run("element without shadow root", func(t *testing.T) {
			hasShadow, err := HasShadowRoot(page.Ctx(), "#result")
			require.NoError(t, err)
			assert.False(t, hasShadow, "expected element to not have shadow root")
		})

		t.Run("nonexistent element", func(t *testing.T) {
			hasShadow, err := HasShadowRoot(page.Ctx(), "#nonexistent")
			require.NoError(t, err)
			assert.False(t, hasShadow, "expected nonexistent element to not have shadow root")
		})
	})
}

func TestGetShadowRootHTML(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMComprehensive)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		t.Run("get shadow root HTML", func(t *testing.T) {
			html, err := GetShadowRootHTML(page.Ctx(), "#host")
			require.NoError(t, err)
			assert.NotEmpty(t, html, "expected non-empty HTML")

			assert.Contains(t, html, "Shadow Content")
			assert.Contains(t, html, "shadow-btn")
		})

		t.Run("element without shadow root returns error", func(t *testing.T) {
			_, err := GetShadowRootHTML(page.Ctx(), "#result")
			assert.Error(t, err, "expected error for element without shadow root")
		})

		t.Run("nonexistent element returns error", func(t *testing.T) {
			_, err := GetShadowRootHTML(page.Ctx(), "#nonexistent")
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestSetFilesInShadowDOM(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowDOMFileInput)
	defer server.Close()

	tmpFile, err := createTempTestFile("test-file.txt", "test content")
	require.NoError(t, err)
	defer func() {
		_ = tmpFile.Close()
		_ = removeTempFile(tmpFile.Name())
	}()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		srcSandbox, err := safedisk.NewNoOpSandbox(filepath.Dir(tmpFile.Name()), safedisk.ModeReadOnly)
		require.NoError(t, err)
		ctx.SrcSandbox = srcSandbox

		t.Run("set files on file input in shadow DOM", func(t *testing.T) {
			err := SetFiles(ctx, "#host >>> #file-input", []string{filepath.Base(tmpFile.Name())})
			require.NoError(t, err)

			time.Sleep(200 * time.Millisecond)

			fileInfo := eventuallyElementText(t, page, "#host >>> #file-info")

			assert.NotEmpty(t, fileInfo)
			assert.NotEqual(t, "No files", fileInfo)
		})

		t.Run("set files on nonexistent element in shadow DOM", func(t *testing.T) {
			err := SetFiles(ctx, "#host >>> #nonexistent", []string{filepath.Base(tmpFile.Name())})
			assert.Error(t, err, "expected error for nonexistent element")
		})
	})
}

func TestClickInShadowDOM_OcclusionReportsFailure(t *testing.T) {
	t.Parallel()
	server := newTestServer(testHTMLShadowOccluded)
	defer server.Close()

	withTestPage(t, server.URL, func(t *testing.T, page *PageHelper) {
		ctx := newActionContext(page)

		err := Click(ctx, "#host >>> #covered-btn")
		require.Error(t, err, "Click() on an occluded shadow element should error, got nil")

		text := eventuallyElementText(t, page, "#result")
		assert.NotEqual(t, "clicked", text, "occluded element should not have received the click")
	})
}
