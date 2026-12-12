package command

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/config"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func TestSplitSuccessAndLiterals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want []string
	}{
		{name: "empty", in: "", want: []string{}},
		{name: "spaces_only", in: "   \u3000\u00a0  ", want: []string{}},
		{name: "simple_tokens", in: "give Steve diamond 64", want: []string{"give", "Steve", "diamond", "64"}},
		{name: "multiple_spaces", in: "  tp   Steve   Alex  ", want: []string{"tp", "Steve", "Alex"}},
		{name: "double_quoted_bedrock_name", in: `tp "Bedrock Player" spawn`, want: []string{"tp", "Bedrock Player", "spawn"}},
		{name: "single_quoted_bedrock_name", in: `tp 'Bedrock Player' 'My Home'`, want: []string{"tp", "Bedrock Player", "My Home"}},
		{name: "nested_opposite_quotes", in: `say "a'b" 'c"d'`, want: []string{"say", "a'b", `c"d`}},
		{name: "empty_quoted_args", in: `cmd "" '' tail`, want: []string{"cmd", "", "", "tail"}},
		{
			name: "no_shell_expansion_escapes_globbing_or_substitution",
			in:   `echo a\b "c\d" "hello\nworld" *.json $HOME $(whoami) ` + "`id`",
			want: []string{"echo", `a\b`, `c\d`, `hello\nworld`, "*.json", "$HOME", "$(whoami)", "`id`"},
		},
		{name: "max_bytes_4096", in: strings.Repeat("a", 4096), want: []string{strings.Repeat("a", 4096)}},
		{
			name: "max_20_args",
			in:   strings.TrimSpace(strings.Repeat("x ", 20)),
			want: slices.Repeat([]string{"x"}, 20),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Split(tc.in)
			if err != nil {
				t.Fatalf("Split(%q) unexpected error: %v", tc.in, err)
			}
			if got == nil {
				t.Fatalf("Split(%q) returned nil slice, want non-nil", tc.in)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("Split(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}

func TestSplitErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "too_long_ascii", in: strings.Repeat("a", 4097), want: "command too long"},
		{name: "too_long_utf8_bytes", in: strings.Repeat("中", 1366), want: "command too long"},
		{name: "newline_control", in: "say\nhi", want: "control character in command"},
		{name: "cr_control", in: "say\rhi", want: "control character in command"},
		{name: "tab_control", in: "say\thi", want: "control character in command"},
		{name: "nul_control", in: "say\x00hi", want: "control character in command"},
		{name: "del_control", in: "say\x7fhi", want: "control character in command"},
		{name: "control_literal_newline_inside_quotes", in: "say \"hello\nworld\"", want: "control character in command"},
		{name: "unterminated_double_quote", in: `tp "Bedrock Player`, want: "unterminated quote"},
		{name: "unterminated_single_quote", in: `tp 'Bedrock Player`, want: "unterminated quote"},
		{name: "quote_inside_unquoted_arg_double", in: `foo"bar"`, want: "quote inside argument"},
		{name: "quote_inside_unquoted_arg_single", in: `foo'bar'`, want: "quote inside argument"},
		{name: "chars_after_closing_quote", in: `"foo"bar`, want: "characters after closing quote"},
		{name: "adjacent_quoted_args", in: `"foo""bar"`, want: "characters after closing quote"},
		{name: "too_many_args_21", in: strings.TrimSpace(strings.Repeat("a ", 21)), want: "too many arguments"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Split(tc.in)
			if err == nil {
				t.Fatalf("Split(%q) succeeded with %#v, want error %q", tc.in, got, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Split(%q) error = %q, want substring %q", tc.in, err.Error(), tc.want)
			}
		})
	}
}

func testActor(platform, scope, id string, roles ...string) adapter.Actor {
	return adapter.Actor{
		Identity: adapter.Identity{Platform: platform, Scope: scope, ID: id},
		Roles:    roles,
	}
}

func TestServicePrepareValidationAndSubstitution(t *testing.T) {
	t.Parallel()

	t.Run("substitutes_player_and_positional_args", func(t *testing.T) {
		t.Parallel()
		svc := New()
		cmd := config.Command{
			Name:            "gift",
			Template:        "give {player} {0} {1} {player}",
			Arguments:       []string{`[a-z_]+`, `[1-9][0-9]*`},
			Roles:           []string{"admin", "vip"},
			RequireBinding:  true,
			CooldownSeconds: 30,
		}
		got, err := svc.Prepare(cmd, testActor("qq.numeric", "global", "10001", "member", "vip"), "Steve_01-a.b", []string{"diamond_sword", "2"})
		if err != nil {
			t.Fatalf("Prepare unexpected error: %v", err)
		}
		if got != "give Steve_01-a.b diamond_sword 2 Steve_01-a.b" {
			t.Fatalf("Prepare = %q", got)
		}
	})

	t.Run("bedrock_spaced_name_allowed_when_template_lacks_player", func(t *testing.T) {
		t.Parallel()
		svc := New()
		cmd := config.Command{
			Name:            "ping",
			Template:        "say ping {0}",
			Arguments:       []string{`[a-z]+`},
			RequireBinding:  true,
			CooldownSeconds: 10,
		}
		got, err := svc.Prepare(cmd, testActor("discord", "guild1", "u1"), "Bedrock Player With Spaces", []string{"ok"})
		if err != nil {
			t.Fatalf("Prepare unexpected error for Bedrock player without {player} placeholder: %v", err)
		}
		if got != "say ping ok" {
			t.Fatalf("Prepare = %q", got)
		}
	})

	t.Run("player_placeholder_safety_rules", func(t *testing.T) {
		t.Parallel()
		cmd := config.Command{
			Name:            "tp",
			Template:        "tp {player} spawn",
			RequireBinding:  false,
			CooldownSeconds: 5,
		}
		badPlayers := []string{
			"",
			"Bedrock Player",
			"Steve;op",
			"Steve{0}",
			"Steve/op",
			"Steve$1",
			strings.Repeat("a", 65),
		}
		for _, p := range badPlayers {
			svc := New()
			_, err := svc.Prepare(cmd, testActor("qq.numeric", "global", "10001"), p, nil)
			if !fault.Is(err, "INVALID_INPUT") {
				t.Fatalf("player=%q: expected INVALID_INPUT, got %v", p, err)
			}
		}

		svc := New()
		got, err := svc.Prepare(cmd, testActor("qq.numeric", "global", "10001"), strings.Repeat("A", 64), nil)
		if err != nil || !strings.HasPrefix(got, "tp "+strings.Repeat("A", 64)) {
			t.Fatalf("64-char valid player failed: got=%q err=%v", got, err)
		}
	})

	t.Run("argument_count_roles_and_binding_errors", func(t *testing.T) {
		t.Parallel()
		svc := New()
		cmd := config.Command{
			Name:            "kick",
			Template:        "kick {player} {0}",
			Arguments:       []string{`[a-z]+`},
			Roles:           []string{"admin", "mod"},
			RequireBinding:  true,
			CooldownSeconds: 10,
		}

		if _, err := svc.Prepare(cmd, testActor("qq.numeric", "global", "1", "admin"), "Steve", nil); !fault.Is(err, "INVALID_INPUT") {
			t.Fatalf("expected INVALID_INPUT for arg count mismatch, got %v", err)
		}
		if _, err := svc.Prepare(cmd, testActor("qq.numeric", "global", "1", "guest"), "Steve", []string{"spam"}); !fault.Is(err, "FORBIDDEN") {
			t.Fatalf("expected FORBIDDEN for missing role, got %v", err)
		}
		if _, err := svc.Prepare(cmd, testActor("qq.numeric", "global", "1"), "Steve", []string{"spam"}); !fault.Is(err, "FORBIDDEN") {
			t.Fatalf("expected FORBIDDEN for empty actor roles, got %v", err)
		}
		if _, err := svc.Prepare(cmd, testActor("qq.numeric", "global", "1", "mod"), "", []string{"spam"}); !fault.Is(err, "BINDING_REQUIRED") {
			t.Fatalf("expected BINDING_REQUIRED for empty player, got %v", err)
		}
	})

	t.Run("argument_safety_and_regex_anchoring", func(t *testing.T) {
		t.Parallel()
		svc := New()
		permissiveCmd := config.Command{
			Name:            "echo",
			Template:        "say {0}",
			Arguments:       []string{`.*`},
			CooldownSeconds: 1,
		}
		badArgs := []string{
			strings.Repeat("a", 257),
			"a\rb",
			"a\nb",
			"a\x00b",
			"a;op",
			"a{0}",
			"a}",
		}
		for _, arg := range badArgs {
			if _, err := svc.Prepare(permissiveCmd, testActor("discord", "g", "u"), "", []string{arg}); !fault.Is(err, "INVALID_INPUT") {
				t.Fatalf("arg=%q: expected INVALID_INPUT, got %v", arg, err)
			}
		}
		// Exactly 256 bytes is allowed.
		if got, err := svc.Prepare(permissiveCmd, testActor("discord", "g", "u2"), "", []string{strings.Repeat("a", 256)}); err != nil || len(got) != 4+256 {
			t.Fatalf("256-byte arg failed: got=%d err=%v", len(got), err)
		}

		// Alternation pattern must be anchored across the whole argument.
		teamCmd := config.Command{
			Name:            "team",
			Template:        "team join {0}",
			Arguments:       []string{`red|blue`},
			CooldownSeconds: 1,
		}
		for _, bad := range []string{"redblue", "xred", "bluex"} {
			if _, err := svc.Prepare(teamCmd, testActor("discord", "g", "u3"), "", []string{bad}); !fault.Is(err, "INVALID_INPUT") {
				t.Fatalf("anchored alternation allowed %q, err=%v", bad, err)
			}
		}
		if got, err := svc.Prepare(teamCmd, testActor("discord", "g", "u4"), "", []string{"blue"}); err != nil || got != "team join blue" {
			t.Fatalf("expected 'team join blue', got %q (err=%v)", got, err)
		}
	})
}

func TestServicePrepareCooldownsPruningCapacityAndConcurrency(t *testing.T) {
	t.Parallel()

	t.Run("cooldown_isolation_failure_nonconsumption_and_expiry_pruning", func(t *testing.T) {
		t.Parallel()
		svc := New()
		cmdA := config.Command{Name: "heal", Template: "heal {player}", RequireBinding: true, CooldownSeconds: 60}
		cmdB := config.Command{Name: "feed", Template: "feed {player}", RequireBinding: true, CooldownSeconds: 60}

		actorQQNum := testActor("qq.numeric", "global", "12345")
		actorQQOff := testActor("qq.official", "global", "12345") // Same ID, different platform.
		actorScope := testActor("qq.numeric", "app2", "12345")   // Same ID, different scope.

		// Validation failure must NOT consume cooldown.
		if _, err := svc.Prepare(cmdA, actorQQNum, "", nil); !fault.Is(err, "BINDING_REQUIRED") {
			t.Fatalf("expected BINDING_REQUIRED, got %v", err)
		}
		if _, err := svc.Prepare(cmdA, actorQQNum, "Steve", nil); err != nil {
			t.Fatalf("expected valid call after failed call, got %v", err)
		}

		// Same command + same actor is rate-limited immediately.
		if _, err := svc.Prepare(cmdA, actorQQNum, "Steve", nil); !fault.Is(err, "RATE_LIMITED") {
			t.Fatalf("expected RATE_LIMITED, got %v", err)
		}

		// Different command for same actor succeeds.
		if _, err := svc.Prepare(cmdB, actorQQNum, "Steve", nil); err != nil {
			t.Fatalf("different command should not share cooldown: %v", err)
		}

		// Different platform or scope with same ID succeeds.
		if _, err := svc.Prepare(cmdA, actorQQOff, "Steve", nil); err != nil {
			t.Fatalf("different platform should not share cooldown: %v", err)
		}
		if _, err := svc.Prepare(cmdA, actorScope, "Steve", nil); err != nil {
			t.Fatalf("different scope should not share cooldown: %v", err)
		}

		// Different server nodes with identical command names keep independent cooldowns.
		cmdOtherNode := config.Command{Name: "heal", NodeID: "srv-2", Template: "heal {player}", RequireBinding: true, CooldownSeconds: 60}
		if _, err := svc.Prepare(cmdOtherNode, actorQQNum, "Steve", nil); err != nil {
			t.Fatalf("different node should not share cooldown: %v", err)
		}

		// Backdate one cooldown deterministically to verify pruning without sleeping.
		expiredKey := cooldownKey(cmdA, actorQQNum)
		svc.mu.Lock()
		svc.cooldowns[expiredKey] = time.Now().Add(-time.Second)
		svc.mu.Unlock()

		if _, err := svc.Prepare(cmdA, actorQQNum, "Steve", nil); err != nil {
			t.Fatalf("expected expired cooldown to be pruned and call to succeed, got %v", err)
		}
	})

	t.Run("cooldown_zero_does_not_rate_limit", func(t *testing.T) {
		t.Parallel()
		svc := New()
		cmd := config.Command{Name: "ping", Template: "say ping", CooldownSeconds: 0}
		actor := testActor("discord", "g1", "u1")
		for i := range 3 {
			if _, err := svc.Prepare(cmd, actor, "", nil); err != nil {
				t.Fatalf("iteration %d: unexpected error %v", i, err)
			}
		}
	})

	t.Run("capacity_limit_10000_active_cooldowns", func(t *testing.T) {
		t.Parallel()
		svc := New()
		cmd := config.Command{Name: "ping", Template: "say ping", CooldownSeconds: 60}
		future := time.Now().Add(time.Minute)

		svc.mu.Lock()
		for i := range 10000 {
			key := fmt.Sprintf("ping\x1fdiscord\x1fg\x1fu-%d", i)
			svc.cooldowns[key] = future
		}
		svc.mu.Unlock()

		if _, err := svc.Prepare(cmd, testActor("discord", "g", "overflow"), "", nil); !fault.Is(err, "BUSY") {
			t.Fatalf("expected BUSY at 10000 active cooldowns, got %v", err)
		}

		// Expiring one entry frees a slot on the next Prepare call.
		svc.mu.Lock()
		svc.cooldowns["ping\x1fdiscord\x1fg\x1fu-0"] = time.Now().Add(-time.Millisecond)
		svc.mu.Unlock()

		if _, err := svc.Prepare(cmd, testActor("discord", "g", "recovered"), "", nil); err != nil {
			t.Fatalf("expected Prepare to succeed after pruning expired entry, got %v", err)
		}
	})

	t.Run("concurrent_prepare_same_actor_only_one_passes", func(t *testing.T) {
		t.Parallel()
		svc := New()
		cmd := config.Command{Name: "once", Template: "say {player}", RequireBinding: true, CooldownSeconds: 60}
		actor := testActor("qq.numeric", "global", "42")

		const workers = 16
		var wg sync.WaitGroup
		results := make(chan error, workers)
		start := make(chan struct{})
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := svc.Prepare(cmd, actor, "Steve", nil)
				results <- err
			}()
		}
		close(start)
		wg.Wait()
		close(results)

		okCount := 0
		rateLimitedCount := 0
		for err := range results {
			if err == nil {
				okCount++
			} else if fault.Is(err, "RATE_LIMITED") {
				rateLimitedCount++
			} else {
				t.Fatalf("unexpected concurrent error: %v", err)
			}
		}
		if okCount != 1 || rateLimitedCount != workers-1 {
			t.Fatalf("expected 1 success and %d RATE_LIMITED, got %d/%d", workers-1, okCount, rateLimitedCount)
		}
	})
}
