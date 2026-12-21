# NAS file drive (WebDAV)

> Language: English | [简体中文](../zh-cn/docs/nas-drive-design.md)

Date: 2026-12-18. Status: both phases implemented in source (phase 2 off by default), verified on 252. Scope: Gateway document target resolution, the new package `internal/nasdrive`, the edit result reply, and the connection between the Gateway and fnOS on the same host. No client UI changes.

## 1. Goal

The owner keeps their files on an fnOS NAS. SparkClaw reaches it over WebDAV:

- **Phase 1 (read-only):** when the owner names a file on the NAS in a conversation, for example "看看 NAS 里的 2025年报.pdf" or "把 合同/租房合同.docx 总结一下", SparkClaw finds it on the NAS by name and answers with the existing document read pipeline.
- **Phase 2 (write-back):** after a NAS file is edited or converted, the result file is saved back to the NAS folder of the original, and the reply says where.

Outside this version: overwriting the original, deleting/renaming/moving NAS files, content search, directory questions such as "what is on my NAS", a NAS browser on the phone or SparkX, a NAS entry in Settings, and NAS access for external MCP callers.

## 2. Approach

| Option | Verdict |
|---|---|
| **WebDAV client in Gateway that copies files into a reserved workspace directory (chosen)** | Every document gate (preflight, `document.InspectFile`, the document index, the source hash check during edits) works only on regular local files inside the workspace. Downloading a NAS file in full into the workspace `nas/` directory leaves the whole pipeline unchanged. Mail attachments and uploads already work this way. |
| Mount WebDAV as a filesystem (davfs2/rclone mount) as the workspace | Rejected. Reads on the mount hang the whole process when the network stalls; `Lstat`, `O_EXCL` and rename semantics are unreliable on WebDAV mounts; write-back cannot be conditional. |
| Make document tools read the remote directly | Rejected. Every reader, the index and every editor would change; the largest change of the three. |

## 3. Connection and configuration

### 3.1 On fnOS (done by the owner)

1. Turn on WebDAV in fnOS under System Settings → File Sharing Protocols → WebDAV, keeping the default HTTP port 5005.
2. Create a dedicated account (for example `sparkclaw`) with access only to the shared folders SparkClaw may use. Read-only for phase 1; read-write for phase 2.
3. The account password is set only in fnOS and never passes through a conversation.

### 3.2 Network

The NAS and the backend run on the same host; the Gateway reaches WebDAV only over local loopback and never across the network.

- On 252, fnOS runs in a QEMU VM whose user-mode network originally forwarded only 5666/5667/22. Add `tcp:127.0.0.1:15005-:5005` to the `hostfwd` list in the VM start script `~/vms/fnos/start.sh`, and apply it at once with the QEMU monitor's `hostfwd_add` without restarting the VM. It binds only to loopback, so other LAN machines cannot see it.
- The Gateway on 252 is a native process (`sparkclaw-lan-252.service`) and connects to `http://127.0.0.1:15005/<shared folder>` directly.
- A Gateway in a container on the same host goes through `host.docker.internal`; the port forward must then bind to the Docker bridge address.

### 3.3 Gateway configuration

Operator configuration (environment) only; no Settings entry:

| Environment variable | Config `nas_drive.*` | Meaning |
|---|---|---|
| `SPARKCLAW_NAS_WEBDAV_URL` | `webdav_url` | WebDAV URL including the shared folder path, for example `http://127.0.0.1:15005/sparkclaw`. Empty means NAS is off. |
| `SPARKCLAW_NAS_WEBDAV_USERNAME` | `username` | fnOS account |
| `SPARKCLAW_NAS_WEBDAV_PASSWORD_FILE` | `password_file` | File holding the password (owner-only; in Docker keep it under `data/memory`, mounted at `/var/lib/sparkclaw/memory`); the password never enters the Store or logs |
| `SPARKCLAW_NAS_WRITE_BACK` | `write_back` | Phase 2 switch, default `false` |

Other limits are code constants: at most 256 MiB per file; a name lookup walks at most 20000 entries, depth 16, 8 seconds; directory listings are cached for 60 seconds; a request times out after 30 seconds (downloads scale with file size).

Non-loopback URLs must use HTTPS; loopback and `host.docker.internal` may use HTTP (the traffic never leaves the host).

## 4. `internal/nasdrive`

### 4.1 WebDAV client

Standard library only; no new dependency. Basic authentication.

| Method | WebDAV request | Use |
|---|---|---|
| `Stat` | `PROPFIND Depth: 0` | Size, modification time and ETag of one file |
| `List` | `PROPFIND Depth: 1` | List one folder |
| `Download` | `GET` | Stream into a local temporary file; abort past the limit |
| `Create` | `PUT` to a temporary name + `MOVE Overwrite: F` | Create only, never overwrite: upload to a hidden temporary name in the same folder, then rename to the target; the server answers 412 when the target exists |
| `Delete` | `DELETE` | Only to clean up our own temporary upload after a failure |

Paths are always slash-separated and relative to the shared folder root; `..`, backslashes, control characters and absolute paths are rejected; each segment is percent-encoded separately. An href in a `PROPFIND` answer must still be under the root after decoding, or it is dropped. Names are compared after Unicode NFC normalization (files uploaded from a Mac often have NFD names).

File version: the ETag when present, otherwise modification time + size.

Error classes: `auth_failed` (401/403), `not_found` (404), `exists` (412, target exists), `too_large`, `unavailable` (no connection, timeout, 5xx), `invalid`.

### 4.2 Finding a file by name

The input is the filename token T extracted from the owner's sentence by the existing `documentRoutePaths`, which also captures Chinese words written right before the name (for example "看看我NAS里的年报.pdf").

1. Walk the NAS breadth-first, skipping folders whose names start with `.`, `@` or `#` (for example `@eaDir`, `#recycle`); the result is cached for 60 seconds.
2. For each file's relative path P, take the longest path suffix, starting from the last segment, that occurs as a suffix of T (case-insensitive, after NFC normalization); it must contain at least the full filename. Its length is the score. A suffix right after an ASCII letter or digit does not count: "2023年报.pdf" does not select "年报.pdf".
3. One best score: selected. Several tied: if the sentence says 根目录 before the name, or names a folder that belongs to none of them ("NAS/会议纪要.docx"), the outermost one is selected; otherwise ambiguous, and the owner is asked to add the folder. None: not found.

Example: the NAS holds `年报.pdf`, `合同/年报.pdf` and `2024年报.pdf`.

| Owner says | Result |
|---|---|
| 看看我NAS里的2024年报.pdf | `2024年报.pdf` |
| 看看 合同/年报.pdf | `合同/年报.pdf` |
| 看看我NAS里的年报.pdf | Ambiguous (`年报.pdf` and `合同/年报.pdf` tie) |
| 看看我NAS里的2023年报.pdf | Not found |
| 看看根目录的年报.pdf | `年报.pdf` |

The name must include its extension. This is a limit of the existing extraction rule and is not relaxed in this version. Only document and image extensions (pdf, doc/docx, xls/xlsx, ppt/pptx, txt, md, csv, json, rtf and common image formats) are looked up on the NAS, so a domain such as "example.org" never triggers a lookup.

### 4.3 Copying into the workspace

NAS path `P` maps to `nas/P` in the workspace. Each local copy has a sidecar `.sparkclaw/state/nas/<SHA-256 of the local path>.json` with the remote path, remote version, size, local SHA-256 and fetch time.

1. `Stat` the remote. Same version as the sidecar and the local SHA-256 unchanged: use the local copy.
2. Otherwise download to a temporary file in the same folder, check the size, atomically rename over the local copy, then write the sidecar. The local copy is only a cache; replacing it loses no owner data.
3. Files under `nas/` pass the same preflight as any workspace file (inside the workspace, regular file, not a symlink, format sniffing).

## 5. Phase 1: reading

### 5.1 Integration point

When `ResolveDocumentContext` (`internal/agent/documents/context_resolution.go`) handles a file named in the sentence, it looks in order at current-turn attachments → conversation attachments → document records. When all miss and the file is not in the workspace either, it currently emits a reference to a missing path, and preflight blocks with `document_path_unavailable`. New step: at that point, if a NAS is configured, look the name up on the NAS (4.2); on a hit, copy it to `nas/P` (4.3) and point the reference at that local path. Preflight, document records, reading and indexing are unchanged.

The host gains an optional capability (a separate interface beside `DocumentRecordHost`). Without a NAS configuration it is absent and behaviour is exactly as today. External MCP calls go through `ResolveExternalMCPDocumentContext` and do not reach the NAS.

### 5.2 Follow-up questions

When a follow-up does not name the file ("再说说第二章"), the document record points at `nas/P`. The remote is `Stat`-ed first here too: a changed version is fetched again; if the NAS is unreachable or the file is gone, the local copy is used — it is the version already read in the conversation.

### 5.3 Failure replies

`DocumentContextResolution` gains `UnavailableReason`. The places that hard-code `conversation_file_unavailable` (routing, request delivery, the prompt) use this reason first.

| Reason | Reply |
|---|---|
| Not on the NAS | Existing `document_path_unavailable`: "找不到要处理的文件，请确认文件名和位置后重试。" |
| `nas_file_ambiguous` | "NAS 上有多个同名文件，请带上所在文件夹再说一次，例如“合同/年报.pdf”；最外层的那份可以说“根目录的年报.pdf”。" |
| `nas_unavailable` | "暂时连不上 NAS，请确认飞牛已开机、WebDAV 已开启后再试。" |
| `nas_auth_failed` | "NAS 拒绝了 SparkClaw 的账号，请检查飞牛里为 SparkClaw 设置的账号和权限。" |
| `nas_file_too_large` | "这个文件超过 256 MB，不支持从 NAS 读取。" |

English replies carry the same meaning.

## 6. Phase 2: write-back

### 6.1 Trigger

A workflow produced a file (document edit, format conversion and so on), the output is under `nas/`, and `write_back` is on. Edit outputs are already written next to their input (`nas/合同/年报-2.docx`), so the remote target is the path without the `nas/` prefix.

### 6.2 Rules

- **Create only, never overwrite.** Use `Create` (4.1). When the name is taken, try `年报-3.docx`, `年报-4.docx` … following the existing version naming rule.
- The original is never touched, matching the existing rule that edits always save a separate copy.
- After a successful write, a sidecar is written for the output so it becomes a NAS copy too: follow-ups and further edits on it also go back to the NAS.
- Idempotent: an output that already has a sidecar whose remote file exists with the same version is not uploaded again, so regenerating the reply does not create duplicate files.
- Unknown outcome (for example a `MOVE` timeout): `Stat` the target; present with the same size counts as success, otherwise it is reported as failed. A temporary file left by a failed upload is deleted on a best-effort basis.

### 6.3 Reply

The edit result reply used to carry only the attachment. After write-back one line is added:

- Success: "已保存到 NAS：合同/年报-2.docx"
- Failure: "修改结果没能保存到 NAS（reason），可以先用附件里的文件。" The attachment is still sent.

## 7. Security

- SparkClaw uses a dedicated fnOS account; what it can see is set by fnOS shared folder permissions, and in phase 1 fnOS itself enforces read-only.
- The password lives only in a file on the Gateway host; logs and audit record relative paths, sizes and error classes, never file content.
- Create-only writes mean SparkClaw never deletes or rewrites an existing NAS file (the only `DELETE` targets its own just-uploaded temporary file).
- External MCP callers cannot read the NAS through SparkClaw.

## 8. Verification

- Unit tests against a `golang.org/x/net/webdav` test server with basic authentication: PROPFIND parsing, path escapes, NFC names, the download limit, create-only conflicts and renaming, unknown-outcome reconciliation, name lookup scoring and ambiguity, cache reuse and refetch, sidecar idempotency.
- Resolution tests: missing locally but on the NAS → reference to `nas/P`; ambiguous, unreachable and unconfigured cases give their reasons and leave existing behaviour unchanged.
- Real device: with WebDAV on in fnOS on 252, read a NAS PDF/DOCX from a phone conversation, then edit a DOCX and confirm a new file appears on the NAS with the original unchanged.

## 9. Implementation order

1. `internal/nasdrive`: client, lookup, copy, write-back, with unit tests.
2. Configuration and assembly (`cmd/sparkclaw`).
3. Phase 1: resolution, failure reasons, follow-up refresh.
4. Phase 2: write-back in the result reply, off by default.
5. Deployment and verification: WebDAV and the account in fnOS (owner), VM port forward, the environment of the Gateway on 252, then verification on 252.
