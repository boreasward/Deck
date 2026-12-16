package main

import "testing"

func TestWebWindow(t *testing.T) {
	w := webWindow()
	if w.URL != "/" || w.Content != nil || w.MinWidth != 960 || w.MinHeight != 600 {
		t.Fatalf("默认入口应为 960×600 以上的正式 WebView，实际 %q %d×%d", w.URL, w.MinWidth, w.MinHeight)
	}
}
