package forwarding

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func TestRouterFromBot(t *testing.T) {
	t.Parallel()

	conv := adapter.Conversation{
		Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10001"},
		Kind:     "group",
	}
	routes := []config.Route{
		{ID: "r1", ConnectionID: "bot-a", Conversation: conv, NodeIDs: []string{"n1"}},
		{ID: "r2", ConnectionID: "bot-b", Conversation: conv, NodeIDs: []string{"n2"}},
		{
			ID:           "r3",
			ConnectionID: "bot-a",
			Conversation: adapter.Conversation{
				Identity: adapter.Identity{Platform: "qq.official", Scope: "global", ID: "10001"},
				Kind:     "group",
			},
			NodeIDs: []string{"n3"},
		},
		{
			ID:           "r4",
			ConnectionID: "bot-a",
			Conversation: adapter.Conversation{
				Identity: adapter.Identity{Platform: "qq.numeric", Scope: "app2", ID: "10001"},
				Kind:     "group",
			},
			NodeIDs: []string{"n4"},
		},
		{
			ID:           "r5",
			ConnectionID: "bot-a",
			Conversation: adapter.Conversation{
				Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10001"},
				Kind:     "private",
			},
			NodeIDs: []string{"n5"},
		},
		{
			ID:           "r6",
			ConnectionID: "bot-a",
			Conversation: adapter.Conversation{
				Identity: adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: "10002"},
				Kind:     "group",
			},
			NodeIDs: []string{"n6"},
		},
		{ID: "r7", ConnectionID: "bot-a", Conversation: conv, NodeIDs: []string{"n7"}},
	}

	router := New(routes)

	got := router.FromBot(adapter.Event{ConnectionID: "bot-a", Conversation: conv})
	if len(got) != 2 || got[0].ID != "r1" || got[1].ID != "r7" {
		t.Fatalf("FromBot matched %#v, want [r1, r7]", got)
	}

	none := router.FromBot(adapter.Event{
		ConnectionID: "unknown-bot",
		Conversation: conv,
	})
	if none == nil || len(none) != 0 {
		t.Fatalf("FromBot unmatched = %#v, want non-nil empty slice", none)
	}
}

func TestRouterFromGame(t *testing.T) {
	t.Parallel()

	routes := []config.Route{
		{ID: "r1", NodeIDs: []string{"lobby", "survival"}},
		{ID: "r2", NodeIDs: []string{"creative"}},
		{ID: "r3", NodeIDs: []string{"skyblock", "survival", "hub"}},
	}
	router := New(routes)

	got := router.FromGame("survival")
	if len(got) != 2 || got[0].ID != "r1" || got[1].ID != "r3" {
		t.Fatalf("FromGame(survival) = %#v, want [r1, r3]", got)
	}

	if got := router.FromGame("hub"); len(got) != 1 || got[0].ID != "r3" {
		t.Fatalf("FromGame(hub) = %#v, want [r3]", got)
	}

	for _, unmatched := range []string{"", "surv", "unknown"} {
		res := router.FromGame(unmatched)
		if res == nil || len(res) != 0 {
			t.Fatalf("FromGame(%q) = %#v, want non-nil empty slice", unmatched, res)
		}
	}
}

func TestClean(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		in       string
		maxRunes int
		want     string
	}{
		{name: "plain_within_limit", in: "Hello Steve!", maxRunes: 20, want: "Hello Steve!"},
		{name: "strip_mc_formatting_codes", in: "§aHello §l§oWorld§r!", maxRunes: 50, want: "Hello World!"},
		{name: "trailing_section_sign", in: "Hello§", maxRunes: 50, want: "Hello"},
		{name: "double_section_sign_skips_one_rune", in: "§§aHello", maxRunes: 50, want: "aHello"},
		{name: "section_before_newline_and_cjk", in: "a§\nb§中c", maxRunes: 50, want: "abc"},
		{name: "newline_and_tab_become_space", in: "a\nb\tc", maxRunes: 50, want: "a b c"},
		{name: "crlf_and_other_controls_stripped", in: "one\r\ntwo\x00\x07\x1b\x7f\u0085three", maxRunes: 50, want: "one twothree"},
		{name: "exact_rune_limit_no_ellipsis", in: "你好世界", maxRunes: 4, want: "你好世界"},
		{name: "truncates_by_rune_with_ellipsis", in: "你好世界!", maxRunes: 4, want: "你好世界…"},
		{name: "stripped_codes_do_not_consume_budget", in: "§a\x00你好§b世界", maxRunes: 3, want: "你好世…"},
		{name: "normalized_spaces_consume_budget", in: "a\nb\tc", maxRunes: 3, want: "a b…"},
		{name: "emoji_rune_count", in: "😀😁😂😃", maxRunes: 2, want: "😀😁…"},
		{name: "zero_budget_with_output", in: "abc", maxRunes: 0, want: "…"},
		{name: "zero_budget_when_all_stripped", in: "§a\x00\x1b", maxRunes: 0, want: ""},
		{name: "empty_input", in: "", maxRunes: 10, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Clean(tc.in, tc.maxRunes)
			if got != tc.want {
				t.Fatalf("Clean(%q, %d) = %q, want %q", tc.in, tc.maxRunes, got, tc.want)
			}
		})
	}
}

func TestText(t *testing.T) {
	t.Parallel()

	t.Run("empty_segments", func(t *testing.T) {
		t.Parallel()
		if got := Text(adapter.Message{}); got != "" {
			t.Fatalf("Text(empty) = %q, want empty", got)
		}
	})

	t.Run("segment_types_and_cleaning", func(t *testing.T) {
		t.Parallel()
		msg := adapter.Message{
			ReplyTo: "msg-1",
			Segments: []adapter.Segment{
				{Type: "reply", MessageID: "msg-1"},
				{Type: "mention", Target: &adapter.Identity{Platform: "discord", Scope: "g", ID: "u1"}},
				{Type: "text", Text: " §bhello\nworld\x00 "},
				{Type: "image", URL: "https://example.com/a.png"},
				{Type: "audio"},
				{Type: "unknown"},
			},
		}
		got := Text(msg)
		want := "[@用户] hello world [图片][附件][附件]"
		if got != want {
			t.Fatalf("Text() = %q, want %q", got, want)
		}
	})

	t.Run("truncates_at_2000_runes", func(t *testing.T) {
		t.Parallel()
		exact := strings.Repeat("界", 2000)
		if got := Text(adapter.Text(exact)); got != exact {
			t.Fatalf("exact 2000-rune message was altered: len=%d", utf8.RuneCountInString(got))
		}

		over := adapter.Message{
			Segments: []adapter.Segment{
				{Type: "text", Text: strings.Repeat("界", 1998)},
				{Type: "image"}, // 4 runes: "[图片]" -> total 2002 runes
			},
		}
		got := Text(over)
		runes := []rune(got)
		if len(runes) != 2001 {
			t.Fatalf("expected 2001 runes (2000 + ellipsis), got %d", len(runes))
		}
		if runes[2000] != '…' {
			t.Fatalf("expected trailing ellipsis, got %q", runes[2000])
		}
		if !slices.Equal(runes[:1998], []rune(strings.Repeat("界", 1998))) {
			t.Fatalf("unexpected prefix before image placeholder")
		}
		if string(runes[1998:2000]) != "[图" {
			t.Fatalf("expected truncated image tag '[图', got %q", string(runes[1998:2000]))
		}
	})
}
