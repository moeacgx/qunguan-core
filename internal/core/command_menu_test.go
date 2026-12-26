package core

import (
	"context"
	"slices"
	"testing"

	"qunguan/internal/tg"
)

type commandMenuCall struct {
	method   string
	scope    string
	language string
	commands []tg.BotCommand
}

type commandMenuRecorder struct {
	calls []commandMenuCall
}

func (r *commandMenuRecorder) SetCommands(_ context.Context, scope, language string, commands []tg.BotCommand) error {
	r.calls = append(r.calls, commandMenuCall{
		method:   "setMyCommands",
		scope:    scope,
		language: language,
		commands: slices.Clone(commands),
	})
	return nil
}

func (r *commandMenuRecorder) DeleteCommands(_ context.Context, scope, language string) error {
	r.calls = append(r.calls, commandMenuCall{
		method:   "deleteMyCommands",
		scope:    scope,
		language: language,
	})
	return nil
}

func TestSyncCommandMenusKeepsGroupListShort(t *testing.T) {
	var rec commandMenuRecorder
	syncCommandMenus(context.Background(), &rec)

	wantCommands := map[string][]string{
		"all_group_chats":   {"mute", "unmute", "kick", "ban"},
		"all_private_chats": {"start", "revive", "manage"},
	}
	if len(rec.calls) != 8 {
		t.Fatalf("command menu calls = %d, want 8", len(rec.calls))
	}
	seen := map[string]bool{}
	for _, language := range []string{"", "zh"} {
		gotScopes := make([]string, 0, 4)
		for _, call := range rec.calls {
			if call.language != language {
				continue
			}
			gotScopes = append(gotScopes, call.method+":"+call.scope)
			switch call.method {
			case "deleteMyCommands":
				if call.scope != "default" && call.scope != "all_chat_administrators" {
					t.Fatalf("unexpected delete scope %q", call.scope)
				}
				seen[call.method+"/"+call.scope+"/"+call.language] = true
			case "setMyCommands":
				expected, ok := wantCommands[call.scope]
				if !ok {
					t.Fatalf("unexpected set scope %q", call.scope)
				}
				got := make([]string, 0, len(call.commands))
				for _, command := range call.commands {
					got = append(got, command.Command)
				}
				if !slices.Equal(got, expected) {
					t.Fatalf("%s/%q commands = %v, want %v", call.scope, call.language, got, expected)
				}
				seen[call.method+"/"+call.scope+"/"+call.language] = true
			default:
				t.Fatalf("unexpected command menu method %q", call.method)
			}
		}
		wantScopes := []string{
			"deleteMyCommands:default",
			"deleteMyCommands:all_chat_administrators",
			"setMyCommands:all_group_chats",
			"setMyCommands:all_private_chats",
		}
		if !slices.Equal(gotScopes, wantScopes) {
			t.Fatalf("language %q call order = %v, want %v", language, gotScopes, wantScopes)
		}
	}
	for _, language := range []string{"", "zh"} {
		for _, scope := range []string{"default", "all_chat_administrators"} {
			if !seen["deleteMyCommands/"+scope+"/"+language] {
				t.Fatalf("missing delete %s/%q", scope, language)
			}
		}
		for _, scope := range []string{"all_group_chats", "all_private_chats"} {
			if !seen["setMyCommands/"+scope+"/"+language] {
				t.Fatalf("missing set %s/%q", scope, language)
			}
		}
	}
	if got := groupBotCommands[0]; got.Command != "mute" || got.Description != "禁言成员（默认永久，可加分钟数）" {
		t.Fatalf("mute menu description = %+v", got)
	}
}
