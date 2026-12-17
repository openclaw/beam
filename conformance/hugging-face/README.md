---
tags:
  - traces
configs:
  - config_name: default
    data_files:
      - split: train
        path: traces/*.jsonl
dataset_info:
  features:
    - {name: harness, dtype: string}
    - {name: session_id, dtype: string}
    - {name: prompt, dtype: string}
    - {name: messages, list: json}
    - {name: tools, list: json}
    - {name: metadata, dtype: json}
    - {name: sent_at, dtype: string}
    - {name: num_user_messages, dtype: int64}
    - {name: num_tool_calls, dtype: int64}
    - {name: trace, dtype: json}
    - {name: file_path, dtype: string}
---

# Reviewed Beam conversations

Each row contains one reviewed conversation in Hugging Face's Session Trace
Simple Format. The session header records its source and scope. Selected
packets, attachments and publication manifests live alongside the traces.
