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
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"piko.sh/piko/wdk/browser/internal/browser_provider_chromedp/scripts"
)

var (
	// errNoHistoryEntry is returned when there is no history entry to move to.
	errNoHistoryEntry = errors.New("no history entry in that direction")

	// errListenerStopped is the cause given when a browser event listener is removed
	// because its wait is over.
	errListenerStopped = errors.New("browser event listener stopped")
)

// Navigate navigates to a path, prepending the server URL.
//
// Takes ctx (*ActionContext) which provides the server URL and context.
// Takes path (string) which specifies the path to navigate to.
//
// Returns error when the page is not responsive or navigation fails.
func Navigate(ctx *ActionContext, path string) error {
	url := ctx.ServerURL + path

	timedCtx, cancel := context.WithTimeoutCause(ctx.Ctx, 2*time.Second, fmt.Errorf("navigation Navigate exceeded %s timeout", 2*time.Second))
	defer cancel()

	js := scripts.MustGet(documentReadyStateScript)
	var readyState string
	err := chromedp.Run(timedCtx, chromedp.Evaluate(js, &readyState))
	if err != nil {
		return fmt.Errorf("page not responsive before navigation (likely CDP stuck): %w", err)
	}

	return navigateOnce(ctx, url)
}

// GoBack navigates back in browser history.
//
// Takes ctx (*ActionContext) which provides the browser context for the navigation.
//
// Returns error when there is no earlier entry, the navigation fails, the page does not
// finish loading in time or ctx ends.
func GoBack(ctx *ActionContext) error {
	if err := navigateHistory(ctx, -1, "GoBack"); err != nil {
		return fmt.Errorf("navigating back: %w", err)
	}
	return nil
}

// GoForward navigates forward in browser history.
//
// Takes ctx (*ActionContext) which provides the browser context for the action.
//
// Returns error when there is no later entry, the navigation fails, the page does not
// finish loading in time or ctx ends.
func GoForward(ctx *ActionContext) error {
	if err := navigateHistory(ctx, 1, "GoForward"); err != nil {
		return fmt.Errorf("navigating forward: %w", err)
	}
	return nil
}

// GetTitle returns the current page title.
//
// Takes ctx (*ActionContext) which provides the browser context for the query.
//
// Returns string which is the current page title.
// Returns error when the title cannot be retrieved.
func GetTitle(ctx *ActionContext) (string, error) {
	timedCtx, cancel := context.WithTimeoutCause(ctx.Ctx, 2*time.Second, fmt.Errorf("navigation GetTitle exceeded %s timeout", 2*time.Second))
	defer cancel()

	var title string
	err := chromedp.Run(timedCtx, chromedp.Title(&title))
	if err != nil {
		return "", fmt.Errorf("getting page title: %w", err)
	}
	return title, nil
}

// GetURL returns the current page URL.
//
// Takes ctx (*ActionContext) which provides the browser context for the query.
//
// Returns string which is the current URL of the page.
// Returns error when the URL cannot be retrieved.
func GetURL(ctx *ActionContext) (string, error) {
	timedCtx, cancel := context.WithTimeoutCause(ctx.Ctx, 2*time.Second, fmt.Errorf("navigation GetURL exceeded %s timeout", 2*time.Second))
	defer cancel()

	var url string
	err := chromedp.Run(timedCtx, chromedp.Location(&url))
	if err != nil {
		return "", fmt.Errorf("getting page URL: %w", err)
	}
	return url, nil
}

// Stop stops the current page from loading.
//
// Takes ctx (*ActionContext) which provides the browser context and timeout.
//
// Returns error when the page load cannot be stopped.
func Stop(ctx *ActionContext) error {
	timedCtx, cancel := context.WithTimeoutCause(ctx.Ctx, 2*time.Second, fmt.Errorf("navigation Stop exceeded %s timeout", 2*time.Second))
	defer cancel()

	err := chromedp.Run(timedCtx, chromedp.Stop())
	if err != nil {
		return fmt.Errorf("stopping page load: %w", err)
	}
	return nil
}

// navigateOnce performs a single navigation attempt with verification.
//
// Takes ctx (*ActionContext) which provides the browser context and settings.
// Takes url (string) which specifies the target URL to navigate to.
//
// Returns error when navigation fails, the page appears empty, or the page becomes
// unresponsive after loading.
func navigateOnce(ctx *ActionContext, url string) error {
	timedCtx, cancel := context.WithTimeoutCause(ctx.Ctx, navigationTimeout, fmt.Errorf("navigation navigateOnce exceeded %s timeout", navigationTimeout))
	defer cancel()

	err := chromedp.Run(timedCtx,
		chromedp.Navigate(url),
		chromedp.WaitReady("body"),
	)
	if err != nil {
		return fmt.Errorf("navigating to %s: %w", url, err)
	}

	if err := verifyPageHasContent(timedCtx); err != nil {
		return fmt.Errorf("page loaded but appears empty at %s: %w", url, err)
	}

	_ = WaitStable(timedCtx, stableCheckInterval)

	jsHealth := scripts.MustGet(documentReadyStateScript)
	var readyState string
	err = chromedp.Run(timedCtx, chromedp.Evaluate(jsHealth, &readyState))
	if err != nil {
		return fmt.Errorf("page became unresponsive after navigation: %w", err)
	}

	return nil
}

// verifyPageHasContent checks that the page has a body element with content.
//
// Returns error when the page is unresponsive, the ready state is unexpected, no body
// element exists, or the body is empty.
func verifyPageHasContent(ctx context.Context) error {
	timedCtx, cancel := context.WithTimeoutCause(ctx, 2*time.Second, fmt.Errorf("navigation verifyPageHasContent exceeded %s timeout", 2*time.Second))
	defer cancel()

	js := scripts.MustGet(documentReadyStateScript)
	var readyState string
	err := chromedp.Run(timedCtx, chromedp.Evaluate(js, &readyState))
	if err != nil {
		return fmt.Errorf("page unresponsive after navigation: %w", err)
	}
	if readyState != "complete" && readyState != "interactive" {
		return fmt.Errorf("unexpected ready state after navigation: %s", readyState)
	}

	var html string
	err = chromedp.Run(timedCtx,
		chromedp.OuterHTML("body", &html, chromedp.ByQuery),
	)
	if err != nil {
		return fmt.Errorf("no body element: %w", err)
	}
	if len(strings.TrimSpace(html)) < MinBodyLength {
		return fmt.Errorf("body is empty or nearly empty: %q", html)
	}
	return nil
}

// getCurrentURL safely retrieves the current URL of the page.
//
// Returns string which is the page URL, or "<unknown>" if retrieval fails.
func getCurrentURL(ctx context.Context) string {
	timedCtx, cancel := context.WithTimeoutCause(ctx, domQueryTimeout, fmt.Errorf("navigation getCurrentURL exceeded %s timeout", domQueryTimeout))
	defer cancel()

	var url string
	err := chromedp.Run(timedCtx, chromedp.Location(&url))
	if err != nil {
		return "<unknown>"
	}
	return url
}

// navigateHistory moves through the tab's history by offset entries and waits until the
// main frame shows that entry.
//
// It waits for the frame to commit rather than for a load event, because a page restored
// from the back/forward cache never fires one.
//
// Takes ctx (*ActionContext) which provides the browser context.
// Takes offset (int64) which is -1 to go back and 1 to go forward.
// Takes actionName (string) which names the action in errors.
//
// Returns error when there is no history entry at the offset, the navigation does not
// finish within historyNavigationTimeout, the page does not settle or ctx ends.
func navigateHistory(ctx *ActionContext, offset int64, actionName string) error {
	timedCtx, cancel := context.WithTimeoutCause(ctx.Ctx, historyNavigationTimeout,
		fmt.Errorf("navigation %s exceeded %s timeout", actionName, historyNavigationTimeout))
	defer cancel()

	err := chromedp.Run(timedCtx, chromedp.ActionFunc(func(runCtx context.Context) error {
		current, entries, err := page.GetNavigationHistory().Do(runCtx)
		if err != nil {
			return fmt.Errorf("reading navigation history: %w", err)
		}

		target := current + offset
		if target < 0 || target >= int64(len(entries)) {
			return errNoHistoryEntry
		}

		frameTree, err := page.GetFrameTree().Do(runCtx)
		if err != nil {
			return fmt.Errorf("reading the frame tree: %w", err)
		}

		committed, stopListening := listenForMainFrameCommit(runCtx, frameTree.Frame.ID)
		defer stopListening()

		if err := page.NavigateToHistoryEntry(entries[target].ID).Do(runCtx); err != nil {
			return fmt.Errorf("navigating to history entry: %w", err)
		}

		select {
		case <-committed:
		case <-runCtx.Done():
			return context.Cause(runCtx)
		}
		return waitForDocumentComplete(runCtx)
	}))
	if err != nil {
		return fmt.Errorf("%s: %w", actionName, withContextCause(timedCtx, err))
	}

	if err := WaitStable(ctx.Ctx, stableCheckInterval); err != nil {
		return fmt.Errorf("waiting for page to settle: %w", err)
	}
	return nil
}

// listenForMainFrameCommit returns a channel that is closed when the main frame commits a
// navigation, whether it loads a new document, restores one from the back/forward cache,
// or stays within the same document.
//
// Takes mainFrameID (cdp.FrameID) which identifies the tab's main frame.
//
// Returns <-chan struct{} which is closed on the first main-frame commit.
// Returns func() which stops the listener; call it once the wait is over.
func listenForMainFrameCommit(ctx context.Context, mainFrameID cdp.FrameID) (<-chan struct{}, func()) {
	committed := make(chan struct{})
	closeCommitted := sync.OnceFunc(func() { close(committed) })

	listenCtx, stopListening := context.WithCancelCause(ctx)
	chromedp.ListenTarget(listenCtx, func(ev any) {
		var frameID cdp.FrameID
		switch event := ev.(type) {
		case *page.EventFrameNavigated:
			if event.Frame == nil {
				return
			}
			frameID = event.Frame.ID
		case *page.EventNavigatedWithinDocument:
			frameID = event.FrameID
		default:
			return
		}
		if frameID == mainFrameID {
			closeCommitted()
		}
	})
	return committed, func() { stopListening(errListenerStopped) }
}

// waitForDocumentComplete polls until the current document has finished loading.
//
// Returns error when ctx ends before the document is complete.
func waitForDocumentComplete(ctx context.Context) error {
	ticker := time.NewTicker(DefaultPollingInterval)
	defer ticker.Stop()

	js := scripts.MustGet(documentReadyStateScript)
	for {
		var readyState string
		if err := chromedp.Evaluate(js, &readyState).Do(ctx); err == nil && readyState == "complete" {
			return nil
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-ticker.C:
		}
	}
}
