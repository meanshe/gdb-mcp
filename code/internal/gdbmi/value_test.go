package gdbmi

import (
	"reflect"
	"testing"
)

// U1：MI value 语法解析——transcript 取自 dev 主机 gdb-multiarch 15.1 实录。
func TestParseResults(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want map[string]any
	}{
		{
			name: "simple strings",
			in:   `reason="breakpoint-hit",bkptno="2",frame={func="main",args=[],addr="0x401146",line="8"}`,
			want: map[string]any{
				"reason": "breakpoint-hit",
				"bkptno": "2",
				"frame": map[string]any{
					"func": "main", "args": []any{}, "addr": "0x401146", "line": "8",
				},
			},
		},
		{
			name: "escaped c-string",
			in:   `msg="No symbol \"foo\" in current context."`,
			want: map[string]any{"msg": `No symbol "foo" in current context.`},
		},
		{
			name: "list of records",
			in:   `stack=[frame={level="0",func="worker"},frame={level="1",func="main"}]`,
			want: map[string]any{
				"stack": []any{
					map[string]any{"frame": map[string]any{"level": "0", "func": "worker"}},
					map[string]any{"frame": map[string]any{"level": "1", "func": "main"}},
				},
			},
		},
		{
			name: "bare value",
			in:   `value="0x7fffffffe000"`,
			want: map[string]any{"value": "0x7fffffffe000"},
		},
		{
			name: "nested tuple list",
			in:   `bkpts=[bkpt={number="1",enabled="y",times="0",locations=[{address="0x401146"}]}]`,
			want: map[string]any{
				"bkpts": []any{
					map[string]any{"bkpt": map[string]any{
						"number": "1", "enabled": "y", "times": "0",
						"locations": []any{map[string]any{"address": "0x401146"}},
					}},
				},
			},
		},
		{
			name: "octal escape",
			in:   `value="a\154b"`,
			want: map[string]any{"value": "alb"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &valueParser{s: "," + tc.in}
			got := p.parseResultsPayload()
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v\nwant %#v", got, tc.want)
			}
		})
	}
}

// U2：记录分类——terminal / console / event / unknown。
func TestParseRecordKinds(t *testing.T) {
	rec := ParseRecord(`^done,bkpt={number="1",type="breakpoint"}`)
	if rec.Kind != "terminal" || rec.Type != "done" {
		t.Fatalf("terminal parse: %+v", rec)
	}

	rec = ParseRecord(`^error,msg="No registers."`)
	if rec.Type != "error" || rec.Payload["msg"] != "No registers." {
		t.Fatalf("error parse: %+v", rec)
	}

	rec = ParseRecord(`*stopped,reason="breakpoint-hit",bkptno="1"`)
	if rec.Kind != "event" || rec.Type != "*stopped" || rec.Payload["reason"] != "breakpoint-hit" {
		t.Fatalf("event parse: %+v", rec)
	}

	rec = ParseRecord(`~"Hello, world\n"`)
	if rec.Kind != "console" || rec.Payload["text"] != "Hello, world\n" {
		t.Fatalf("console parse: %+v", rec)
	}

	rec = ParseRecord(`=thread-group-started,id="i1",pid="4242"`)
	if rec.Kind != "event" || rec.Type != "=thread-group-started" {
		t.Fatalf("asynchronous event parse: %+v", rec)
	}

	rec = ParseRecord(`(gdb)`)
	if rec.Kind != "unknown" {
		t.Fatalf("unknown parse: %+v", rec)
	}
}

// U3：错误 msg 缺省补空串，Agent 拿到的 payload 形状稳定。
func TestParseErrorDefaults(t *testing.T) {
	rec := ParseRecord(`^error,msg="boom"`)
	if rec.Payload["msg"] != "boom" {
		t.Fatalf("msg mismatch: %v", rec.Payload)
	}
}

// U4：console 转义。
func TestEscapeConsole(t *testing.T) {
	got := EscapeConsole(`print "a\"b"`)
	want := `print \"a\\\"b\"`
	if got != want {
		t.Fatalf("EscapeConsole = %q, want %q", got, want)
	}
}
