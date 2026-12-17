package sink

import (
	"bytes"
	"encoding/json"
	"path"

	"github.com/parquet-go/parquet-go"
)

// These columns follow HF Datasets' agent trace features. JSON logical types
// keep messages and metadata structured when HF or PyArrow loads the file.
type viewerSchema struct {
	Harness         *string           `parquet:"harness"`
	SessionID       *string           `parquet:"session_id"`
	Prompt          *string           `parquet:"prompt"`
	Messages        []json.RawMessage `parquet:"messages,list,optional" parquet-element:",optional,json"`
	Tools           []json.RawMessage `parquet:"tools,list,optional" parquet-element:",optional,json"`
	Metadata        json.RawMessage   `parquet:"metadata,optional,json"`
	SentAt          *string           `parquet:"sent_at"`
	NumUserMessages *int64            `parquet:"num_user_messages"`
	NumToolCalls    *int64            `parquet:"num_tool_calls"`
	Trace           json.RawMessage   `parquet:"trace,optional,json"`
	FilePath        *string           `parquet:"file_path"`
}

// Parquet readers that open individual shards also need the Dataset feature
// types to decode nested JSON and preserve the STS string in the trace column.
const viewerFeatures = `{"info":{"features":{
"harness":{"dtype":"string","_type":"Value"},
"session_id":{"dtype":"string","_type":"Value"},
"prompt":{"dtype":"string","_type":"Value"},
"messages":{"feature":{"_type":"Json"},"_type":"List"},
"tools":{"feature":{"_type":"Json"},"_type":"List"},
"metadata":{"_type":"Json"},
"sent_at":{"dtype":"string","_type":"Value"},
"num_user_messages":{"dtype":"int64","_type":"Value"},
"num_tool_calls":{"dtype":"int64","_type":"Value"},
"trace":{"_type":"Json"},
"file_path":{"dtype":"string","_type":"Value"}
}}}`

func viewerParquet(trace File) ([]byte, error) {
	lines := bytes.Split(bytes.TrimSuffix(trace.data, []byte{'\n'}), []byte{'\n'})
	var header struct{ Harness, ID, Name string }
	if err := json.Unmarshal(lines[0], &header); err != nil {
		return nil, err
	}
	var numUsers int64
	var prompt parquet.Value
	messages := make([]json.RawMessage, 0, len(lines)-1)
	for _, line := range lines[1:] {
		var envelope struct{ Message json.RawMessage }
		if err := json.Unmarshal(line, &envelope); err != nil {
			return nil, err
		}
		var message struct{ Role, Content string }
		if err := json.Unmarshal(envelope.Message, &message); err != nil {
			return nil, err
		}
		messages = append(messages, envelope.Message)
		if message.Role == "user" {
			if numUsers == 0 {
				prompt = parquet.ValueOf(message.Content)
			}
			numUsers++
		}
	}
	metadata, err := json.Marshal(map[string]any{
		"trace_type": "sts", "harness": header.Harness, "session_id": header.ID,
		"title": header.Name, "turn_count": numUsers, "source_file": path.Base(trace.Path),
	})
	if err != nil {
		return nil, err
	}
	// HF's trace column is a JSON value containing the original JSONL string.
	raw, err := json.Marshal(string(trace.data))
	if err != nil {
		return nil, err
	}
	// JSON list elements are already encoded values. Write their repetition
	// levels explicitly: a present empty list differs from null, and each
	// later element repeats the same row. The sequence follows viewerSchema.
	var values parquet.Row
	column := 0
	add := func(v parquet.Value) {
		level := 1
		if v.IsNull() {
			level = 0
		}
		values = append(values, v.Level(0, level, column))
		column++
	}
	add(parquet.ValueOf(header.Harness))
	add(parquet.ValueOf(header.ID))
	add(prompt)
	for i, message := range messages {
		values = append(values, parquet.ByteArrayValue(message).Level(min(i, 1), 3, column))
	}
	column++
	values = append(values, parquet.NullValue().Level(0, 1, column)) // present empty tools list
	column++
	add(parquet.ByteArrayValue(metadata))
	add(parquet.NullValue()) // STS projection has no observed per-turn timestamp.
	add(parquet.Int64Value(numUsers))
	add(parquet.Int64Value(0))
	add(parquet.ByteArrayValue(raw))
	add(parquet.ValueOf(trace.Path))

	var buf bytes.Buffer
	// A one-session shard has no useful min/max range for its transcript.
	// Suppress those bounds to avoid duplicating long reviewed text. Use plain
	// pages because CPU-specific compression changes bytes at the same path.
	w := parquet.NewWriter(&buf, parquet.SchemaOf(viewerSchema{}), parquet.CreatedBy("beam-viewer", "1", ""),
		parquet.Compression(&parquet.Uncompressed), parquet.KeyValueMetadata("huggingface", viewerFeatures),
		parquet.DataPageStatistics(false), parquet.SkipPageBounds("trace"), parquet.SkipPageBounds("prompt"),
		parquet.SkipPageBounds("metadata"), parquet.SkipPageBounds("messages", "list", "element"))
	if _, err := w.WriteRows([]parquet.Row{values}); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
