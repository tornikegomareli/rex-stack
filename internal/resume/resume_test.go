package resume

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestAddHooksKeepsTheSettings(t *testing.T) {
	in := `{
  "model": "opus",
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "stop.sh"
          }
        ]
      }
    ],
    "SessionStart": [
      {
        "matcher": "*",
        "hooks": [
          {
            "type": "command",
            "command": "[ -x other.sh ] && other.sh"
          }
        ]
      }
    ]
  },
  "alwaysThinkingEnabled": true
}
`
	out, added, err := addHooks([]byte(in), "'/bin/rexstack' sessions hook")
	if err != nil || !added {
		t.Fatalf("added %v, err %v", added, err)
	}
	s := string(out)
	// The keys keep their order, and the old hooks stay first.
	order := []string{`"model"`, `"Stop"`, `"SessionStart"`, `other.sh`, `sessions hook`, `"SessionEnd"`, `"alwaysThinkingEnabled"`}
	at := 0
	for _, k := range order {
		i := strings.Index(s[at:], k)
		if i < 0 {
			t.Fatalf("%s is missing or out of order in:\n%s", k, s)
		}
		at += i
	}
	// Each line of the old file is still there, as written.
	for _, line := range strings.Split(in, "\n") {
		if !strings.Contains(s, line) {
			t.Errorf("lost the line %q", line)
		}
	}
	again, added, err := addHooks(out, "'/bin/rexstack' sessions hook")
	if err != nil || added || string(again) != s {
		t.Errorf("a second run changes nothing: added %v, err %v", added, err)
	}
}

func TestAddHooksToEmptySettings(t *testing.T) {
	out, added, err := addHooks([]byte(`{}`), "x sessions hook")
	if err != nil || !added {
		t.Fatal(err)
	}
	var m struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []string{"SessionStart", "SessionEnd"} {
		if h := m.Hooks[ev]; len(h) != 1 || h[0].Hooks[0].Command != "x sessions hook" {
			t.Errorf("%s: %+v", ev, h)
		}
	}
}

func TestSessionEndForgetsOnlyWhatThePersonEnded(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("REX_BLOCK", "block:1")
	update(func(s *state) { s.Panes["block:1"] = pane{Session: "s1", Cwd: "/tmp"} })
	end := func(session, reason string) {
		t.Helper()
		in := `{"hook_event_name":"SessionEnd","session_id":"` + session + `","reason":"` + reason + `"}`
		if err := Hook(strings.NewReader(in)); err != nil {
			t.Fatal(err)
		}
	}
	end("s1", "other") // a signal, as when Rex stops
	end("s1", "clear")
	end("s0", "prompt_input_exit") // an older session of the pane
	if _, ok := load().Panes["block:1"]; !ok {
		t.Fatal("the session stays")
	}
	end("s1", "prompt_input_exit")
	if _, ok := load().Panes["block:1"]; ok {
		t.Error("the person ended it, so it goes")
	}
}

func TestCommand(t *testing.T) {
	p := pane{Session: "abc", Cwd: "/Users/me/it's here", Account: "/Users/me/.claude-work"}
	got := command(p, "/Users/me")
	want := `cd '/Users/me/it'\''s here' && CLAUDE_SECURESTORAGE_CONFIG_DIR='/Users/me/.claude-work' claude --resume abc`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := command(pane{Session: "abc", Cwd: "/x"}, "/x"); got != "claude --resume abc" {
		t.Errorf("in its folder, with the default account: %s", got)
	}
}

func TestProcArgs(t *testing.T) {
	argv, env := procArgs(os.Getpid())
	if len(argv) == 0 || !strings.HasSuffix(argv[0], "resume.test") {
		t.Errorf("argv: %q", argv)
	}
	// The kernel has the environment the process started with.
	if lookup(env, "HOME") == "" {
		t.Errorf("no HOME in %d variables", len(env))
	}
}
