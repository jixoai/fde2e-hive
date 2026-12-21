package modeldoc_test

import (
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/modeldoc"
)

const validVisionDoc = `{
  "schemaVersion": 2,
  "providers": [
    {
      "id": "a6api",
      "name": "A6API",
      "access": {"type": "api-key", "ref": "secret:A6API_KEY"},
      "wire": {
        "text": {"type": "openai-chat-completions", "baseUrl": "https://api.a6api.com/v1"},
        "image": {"type": "openai-images", "baseUrl": "https://api.a6api.com/v1"},
        "video": {"type": "openai-videos", "baseUrl": "https://api.a6api.com/v1", "job": "async"}
      }
    }
  ],
  "models": [
    {
      "id": "deepseek-v4.1-flash",
      "providerId": "a6api",
      "kind": "text",
      "capabilities": {
        "input": ["text", "image"],
        "contextWindow": 1000000,
        "maxOutputTokens": 128000,
        "toolCall": true,
        "structuredOutput": true
      }
    },
    {
      "id": "gpt-image-2",
      "providerId": "a6api",
      "kind": "image",
      "capabilities": {"input": ["text"], "outputFormats": ["png"]}
    },
    {
      "id": "MiniMax-H3-Max",
      "providerId": "a6api",
      "kind": "video",
      "capabilities": {"input": ["text"], "durationsSeconds": {"minSeconds": 5, "maxSeconds": 10}, "fps": [24, 30]}
    }
  ],
  "routes": {
    "text": "a6api/deepseek-v4.1-flash",
    "vision": "a6api/deepseek-v4.1-flash",
    "image": "a6api/gpt-image-2",
    "video": "a6api/MiniMax-H3-Max"
  }
}`

func TestParseStrictAcceptsVisionTextModelDoc(t *testing.T) {
	doc, err := modeldoc.ParseStrict([]byte(validVisionDoc))
	if err != nil {
		t.Fatalf("ParseStrict() error = %v", err)
	}
	if doc.SchemaVersion != 2 || len(doc.Providers) != 1 || len(doc.Models) != 3 {
		t.Fatalf("unexpected doc summary: %+v", doc)
	}
	if err := modeldoc.ValidateCredentialsRefs(doc, map[string]string{"A6API_KEY": "sk-x"}); err != nil {
		t.Fatalf("ValidateCredentialsRefs() error = %v", err)
	}
	if err := modeldoc.ValidateCredentialsRefs(doc, map[string]string{}); err == nil || !strings.Contains(err.Error(), "A6API_KEY") {
		t.Fatalf("missing credential accepted: %v", err)
	}
}

func TestParseStrictRoutesAllowVendorModelExternalSpecs(t *testing.T) {
	raw := `{
	  "schemaVersion": 2,
	  "providers": [],
	  "models": [],
	  "routes": {
	    "text": "deepseek:deepseek-v4.1-flash",
	    "image": "openai:gpt-image-2",
	    "vision": "openrouter:anthropic/claude-3.5-sonnet",
	    "decision": "openrouter:anthropic/claude-sonnet-5"
	  }
	}`
	if _, err := modeldoc.ParseStrict([]byte(raw)); err != nil {
		t.Fatalf("external vendor:model routes rejected: %v", err)
	}
}

func TestParseStrictAllowsBenignHeaderAndBaseURLQuery(t *testing.T) {
	raw := `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1?api-version=2024-10-01","headers":{"X-Trace-Id":"trace-123"}}}}],"models":[]}`
	if _, err := modeldoc.ParseStrict([]byte(raw)); err != nil {
		t.Fatalf("benign header/baseUrl query rejected: %v", err)
	}
}

func TestParseStrictRejectsInvalidDocs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "missing schemaVersion",
			raw:  `{"providers":[],"models":[]}`,
			want: "schemaVersion is required",
		},
		{
			name: "v1 schema rejected",
			raw:  `{"schemaVersion":1,"providers":[],"models":[]}`,
			want: "schemaVersion 1 is not supported",
		},
		{
			name: "unknown top-level field",
			raw:  `{"schemaVersion":2,"providers":[],"models":[],"provider":"x"}`,
			want: "unknown field",
		},
		{
			name: "unknown kind",
			raw: `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1"}}}],
			  "models":[{"id":"m","providerId":"p","kind":"audio","capabilities":{"input":["text"]}}]}`,
			want: "is not a model kind",
		},
		{
			name: "wire does not cover kind",
			raw: `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1"}}}],
			  "models":[{"id":"m","providerId":"p","kind":"image","capabilities":{"input":["text"]}}]}`,
			want: "has no wire",
		},
		{
			name: "capability field from another kind",
			raw: `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1"}}}],
			  "models":[{"id":"m","providerId":"p","kind":"text","capabilities":{"input":["text"],"resolutions":[{"width":512,"height":512}]}}]}`,
			want: "unknown field",
		},
		{
			name: "literal credential in access",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"api-key","ref":"sk-literal"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1"}}}],"models":[]}`,
			want: "literal secrets are not allowed",
		},
		{
			name: "credential in header",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1","headers":{"Authorization":"Bearer x"}}}}],"models":[]}`,
			want: "must not carry a credential",
		},
		{
			name: "custom auth header name X-Auth-Token",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1","headers":{"X-Auth-Token":"plain-value"}}}}],"models":[]}`,
			want: "must not carry a credential",
		},
		{
			name: "custom key header name X-Goog-Key",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1","headers":{"X-Goog-Key":"plain-value"}}}}],"models":[]}`,
			want: "must not carry a credential",
		},
		{
			name: "custom header value looks like secret",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1","headers":{"X-Custom":"sk-live-secret123"}}}}],"models":[]}`,
			want: "value looks like a credential",
		},
		{
			name: "baseUrl query with key rejected",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1?api_key=sk-abc"}}}],"models":[]}`,
			want: "must not carry a credential",
		},
		{
			name: "baseUrl query with token rejected",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1?token=abc"}}}],"models":[]}`,
			want: "must not carry a credential",
		},
		{
			name: "baseUrl query with sig rejected",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1?X-Amz-Signature=abc"}}}],"models":[]}`,
			want: "must not carry a credential",
		},
		{
			name: "baseUrl with embedded userinfo",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://user:pass@x.test/v1"}}}],"models":[]}`,
			want: "must not embed credentials",
		},
		{
			name: "video wire requires job",
			raw:  `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"video":{"type":"openai-videos","baseUrl":"https://x.test/v1"}}}],"models":[]}`,
			want: "job is required",
		},
		{
			name: "route unknown role",
			raw:  `{"schemaVersion":2,"providers":[],"models":[],"routes":{"planner":"a6api/m"}}`,
			want: "is not a route role",
		},
		{
			name: "route to undeclared provider",
			raw:  `{"schemaVersion":2,"providers":[],"models":[],"routes":{"text":"ghost/model"}}`,
			want: "is not declared",
		},
		{
			name: "vision route requires image input",
			raw: `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1"}}}],
			  "models":[{"id":"m","providerId":"p","kind":"text","capabilities":{"input":["text"]}}],
			  "routes":{"vision":"p/m"}}`,
			want: "include \"image\"",
		},
		{
			name: "image route to text model",
			raw: `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1"}}}],
			  "models":[{"id":"m","providerId":"p","kind":"text","capabilities":{"input":["text"]}}],
			  "routes":{"image":"p/m"}}`,
			want: "requires model kind \"image\"",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := modeldoc.ParseStrict([]byte(tc.raw))
			if err == nil {
				t.Fatalf("ParseStrict() accepted invalid doc")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestParseStrictRealtimeAndAudioKinds(t *testing.T) {
	raw := `{
	  "schemaVersion": 2,
	  "providers": [
	    {"id":"rt","access":{"type":"none"},"wire":{"realtime":{"type":"openai-realtime","baseUrl":"wss://rt.test/v1"}}},
	    {"id":"audio","access":{"type":"api-key","env":"AUDIO_KEY"},"wire":{
	      "tts":{"type":"openai-audio-speech","baseUrl":"https://a.test/v1"},
	      "asr":{"type":"openai-audio-transcriptions","baseUrl":"https://a.test/v1"}
	    }}
	  ],
	  "models": [
	    {"id":"live","providerId":"rt","kind":"realtime","capabilities":{"input":["audio"],"output":["audio"],"channels":1,"encodings":["pcm16"],"vad":true}},
	    {"id":"voice","providerId":"audio","kind":"tts","capabilities":{"voices":["alloy"],"formats":["mp3"],"sampleRatesHz":[24000],"languages":["zh","en"]}},
	    {"id":"ears","providerId":"audio","kind":"asr","capabilities":{"formats":["wav"],"timestamps":true}}
	  ],
	  "routes": {"realtime":"rt/live","tts":"audio/voice","asr":"audio/ears"}
	}`
	if _, err := modeldoc.ParseStrict([]byte(raw)); err != nil {
		t.Fatalf("ParseStrict() error = %v", err)
	}
}

func TestParseStrictRejectsBadRealtimeAndRanges(t *testing.T) {
	cases := []struct{ name, raw, want string }{
		{
			name: "realtime baseUrl must allow ws or http",
			raw:  `{"schemaVersion":2,"providers":[{"id":"rt","access":{"type":"none"},"wire":{"realtime":{"type":"openai-realtime","baseUrl":"ftp://rt.test/v1"}}}],"models":[]}`,
			want: "must use http or https or ws or wss",
		},
		{
			name: "text input must include text",
			raw: `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"text":{"type":"openai-chat-completions","baseUrl":"https://x.test/v1"}}}],
			  "models":[{"id":"m","providerId":"p","kind":"text","capabilities":{"input":["image"]}}]}`,
			want: "must include \"text\"",
		},
		{
			name: "video duration min > max",
			raw: `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"video":{"type":"openai-videos","baseUrl":"https://x.test/v1","job":"async"}}}],
			  "models":[{"id":"m","providerId":"p","kind":"video","capabilities":{"input":["text"],"durationsSeconds":{"minSeconds":10,"maxSeconds":5}}}]}`,
			want: "must not exceed",
		},
		{
			name: "embedding dimensions required",
			raw: `{"schemaVersion":2,"providers":[{"id":"p","access":{"type":"none"},"wire":{"embedding":{"type":"openai-embeddings","baseUrl":"https://x.test/v1"}}}],
			  "models":[{"id":"m","providerId":"p","kind":"embedding","capabilities":{"input":["text"]}}]}`,
			want: "dimensions is required",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := modeldoc.ParseStrict([]byte(tc.raw))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}
