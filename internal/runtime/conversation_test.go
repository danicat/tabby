// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func assertConversationInvariant(t *testing.T, ar *activeRun) {
	t.Helper()
	total := 0
	for i, e := range ar.conversation {
		if e.Text == "" {
			t.Fatalf("conversation[%d] has empty text", i)
		}
		if !utf8.ValidString(e.Text) {
			t.Fatalf("conversation[%d] contains invalid UTF-8", i)
		}
		total += len(e.Text)
	}
	if ar.conversationBytes != total {
		t.Fatalf("conversationBytes=%d does not match actual sum=%d", ar.conversationBytes, total)
	}
	if ar.conversationBytes > maxConversationSize {
		t.Fatalf("conversationBytes=%d exceeds maxConversationSize=%d", ar.conversationBytes, maxConversationSize)
	}
}

func TestAppendConversationLocked_SingleOversizedEntryCapped(t *testing.T) {
	ar := &activeRun{}
	ts := time.Now().UTC()

	// Seed with an earlier entry, then append a single 2 MiB tool output.
	ar.appendConversationLocked("system", "started", ts, false)
	oversized := strings.Repeat("A", maxConversationSize) + "TAIL_MARKER"
	ar.appendConversationLocked("tool", oversized, ts.Add(time.Second), false)

	assertConversationInvariant(t, ar)
	if len(ar.conversation) != 1 {
		t.Fatalf("expected 1 entry after eviction, got %d", len(ar.conversation))
	}
	if ar.conversation[0].Kind != "tool" {
		t.Fatalf("expected kind=tool, got %q", ar.conversation[0].Kind)
	}
	if len(ar.conversation[0].Text) != maxConversationSize {
		t.Fatalf("expected len=%d, got %d", maxConversationSize, len(ar.conversation[0].Text))
	}
	if !strings.HasSuffix(ar.conversation[0].Text, "TAIL_MARKER") {
		t.Fatalf("expected trailing bytes to be preserved")
	}
}

func TestAppendConversationLocked_CoalescedStreamCapped(t *testing.T) {
	ar := &activeRun{}
	ts := time.Now().UTC()

	ar.appendConversationLocked("tool", "initial tool output", ts, false)

	// Stream 512 chunks of 4 KiB each (2 MiB total) of consecutive coalesced messages.
	chunk := strings.Repeat("x", 4<<10)
	for i := range 512 {
		ar.appendConversationLocked("assistant", chunk, ts.Add(time.Duration(i)*time.Millisecond), true)
		assertConversationInvariant(t, ar)
	}
	ar.appendConversationLocked("assistant", "FINAL_CHUNK", ts.Add(time.Second), true)
	assertConversationInvariant(t, ar)

	if len(ar.conversation) != 1 {
		t.Fatalf("expected 1 coalesced entry, got %d", len(ar.conversation))
	}
	if ar.conversation[0].Kind != "assistant" {
		t.Fatalf("expected kind=assistant, got %q", ar.conversation[0].Kind)
	}
	if !strings.HasSuffix(ar.conversation[0].Text, "FINAL_CHUNK") {
		t.Fatalf("expected trailing chunk to be preserved")
	}
}

func TestAppendConversationLocked_UTF8BoundaryPreserved(t *testing.T) {
	ar := &activeRun{}
	ts := time.Now().UTC()

	// 4-byte UTF-8 rune repeated past maxConversationSize, with a 1-byte prefix
	// so naive byte slicing lands inside a multi-byte rune.
	emoji := "😀" // 4 bytes
	oversized := "a" + strings.Repeat(emoji, maxConversationSize/len(emoji)+10)
	ar.appendConversationLocked("tool", oversized, ts, false)
	assertConversationInvariant(t, ar)
	if !strings.HasSuffix(ar.conversation[0].Text, emoji) {
		t.Fatalf("expected trailing emoji to be preserved")
	}

	// Coalesce additional multi-byte runes on top of a full buffer.
	ar2 := &activeRun{}
	ar2.appendConversationLocked("assistant", "b"+strings.Repeat(emoji, maxConversationSize/len(emoji)-1), ts, true)
	ar2.appendConversationLocked("assistant", strings.Repeat("界", 500), ts.Add(time.Second), true)
	assertConversationInvariant(t, ar2)
	if !strings.HasSuffix(ar2.conversation[0].Text, "界") {
		t.Fatalf("expected trailing CJK rune to be preserved")
	}
}

func TestAppendConversationLocked_LegitimateStreamPreserved(t *testing.T) {
	ar := &activeRun{}
	ts := time.Now().UTC()

	ar.appendConversationLocked("thought", "Analyzing ", ts, true)
	ar.appendConversationLocked("thought", "requirements", ts.Add(time.Second), true)
	ar.appendConversationLocked("tool", "go test ./...", ts.Add(2*time.Second), false)
	ar.appendConversationLocked("assistant", "All checks ", ts.Add(3*time.Second), true)
	ar.appendConversationLocked("assistant", "passed.", ts.Add(4*time.Second), true)
	ar.appendConversationLocked("assistant", "", ts.Add(5*time.Second), true)

	assertConversationInvariant(t, ar)
	if len(ar.conversation) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(ar.conversation))
	}
	if ar.conversation[0].Kind != "thought" || ar.conversation[0].Text != "Analyzing requirements" {
		t.Fatalf("unexpected entry[0]: %+v", ar.conversation[0])
	}
	if ar.conversation[1].Kind != "tool" || ar.conversation[1].Text != "go test ./..." {
		t.Fatalf("unexpected entry[1]: %+v", ar.conversation[1])
	}
	if ar.conversation[2].Kind != "assistant" || ar.conversation[2].Text != "All checks passed." {
		t.Fatalf("unexpected entry[2]: %+v", ar.conversation[2])
	}
}
