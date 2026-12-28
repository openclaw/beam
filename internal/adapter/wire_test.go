package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

type adapterFunc func(context.Context, Request) (any, error)

func (f adapterFunc) Call(c context.Context, r Request) (any, error) { return f(c, r) }

func TestJSONSizeMatchesMarshal(t *testing.T) {
	for _, v := range []any{
		nil, "", "quotes \"\\\n <>& 雪 \u2028\u2029 \xff",
		ListResult{Entries: []Entry{{Selection: "one", Title: "A & B"}}},
		json.RawMessage(" \n { \"x\": [1, 2] } \n"),
	} {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if size, err := JSONSize(v); err != nil || size != len(data) {
			t.Fatalf("%T: size %d, want %d, err %v", v, size, len(data), err)
		}
	}
	if size, err := JSONSize(make(chan int)); err == nil || size != 0 {
		t.Fatalf("unsupported value: size %d, err %v", size, err)
	}
}

func TestClosedRequest(t *testing.T) {
	input := []string{
		`{"protocol":1,"protocol":1,"request":{"op":"capabilities"}}`,
		`{"Protocol":1,"request":{"op":"capabilities"}}`,
		`{"protocol":1,"request":{"op":"capabilities","handle":"extra"}}`,
		`{"protocol":3,"request":{"op":"capabilities"}}`,
		`{"protocol":1,"request":{"op":"read","selection":"a","limit":201}}`,
		`{"protocol":1,"request":{"op":"openCopy","operationId":"x","packet":{"version":2}}}`,
	}
	for _, s := range input {
		if _, err := DecodeRequest([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
func TestMachineReadAndErrors(t *testing.T) {
	data, err := EncodeRequest(Request{Op: "list", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a := adapterFunc(func(ctx context.Context, r Request) (any, error) {
		return ListResult{Entries: []Entry{{Selection: "x", Title: "first"}}}, nil
	})
	code, err := Serve(context.Background(), a, bytes.NewReader(data), &out)
	if code != 0 || err != nil {
		t.Fatal(code, err)
	}
	result, err := DecodeResult(out.Bytes(), "list")
	if err != nil || result.(ListResult).Entries[0].Selection != "x" {
		t.Fatal(result, err)
	}
}

func TestRejectIncompleteOrMismatchedReceipts(t *testing.T) {
	for _, test := range []struct{ op, value string }{
		{"list", `null`}, {"list", `{"entries":null}`}, {"list", `{"Entries":[]}`},
		{"read", `{"items":[]}`}, {"openCopy", `{"state":"ready","handle":"h"}`},
		{"send", `{"state":"pending","requestId":"r","handle":"h"}`},
		{"resolve", `{"state":"unknown"}`},
	} {
		raw := fmt.Sprintf(`{"protocol":1,"ok":true,"result":%s}`, test.value)
		if _, err := DecodeResult([]byte(raw), test.op); err == nil {
			t.Errorf("accepted invalid %s response %s", test.op, test.value)
		}
	}
	env, err := Success(ListResult{})
	if err != nil || string(env.Result) != `{"entries":[]}` {
		t.Fatal(env, err)
	}
}
func TestMain(m *testing.M) {
	switch os.Getenv("BEAM_TEST_EXTERNAL_MODE") {
	case "bad":
		fmt.Print("unstructured diagnostic")
		os.Exit(1)
	case "large":
		fmt.Print(strings.Repeat("x", MaxResponseBytes+100))
		os.Exit(0)
	case "timeout":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "receipt":
		fmt.Print(`{"protocol":1,"ok":true,"result":{"entries":[]}}`)
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func TestExternalBoundary(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ mode, op, code string }{{"receipt", "list", ""}, {"large", "list", "too_large"}, {"bad", "send", "needs_reconciliation"}, {"timeout", "list", "timeout"}} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("BEAM_TEST_EXTERNAL_MODE", tc.mode)
			a := External{Path: path, Timeout: 5 * time.Second}
			if tc.mode == "timeout" {
				a.Timeout = 100 * time.Millisecond
			}
			_, err := a.Call(context.Background(), Request{Op: tc.op, Limit: 1})
			if tc.code == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || Describe(err).Code != tc.code {
				t.Fatalf("got %v, expected %s", err, tc.code)
			}
		})
	}
}
