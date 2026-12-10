# progctl

バックグラウンドで動く長い作業（複数ファイルのダウンロードなど）の進捗を記録し、他のプロセスやエージェントから確認できるようにする CLI です。Linux 専用で、外部への依存はありません。

## インストール

```sh
go install github.com/pithos-day/progctl@latest
```

## 使い方

```sh
id=$(progctl start --label "dataset download" --total 3 --unit files)
nohup ./download.sh "$id" >/dev/null 2>&1 &
progctl update "$id" --pid $!          # 後から pid を設定する

# download.sh の中で
progctl update "$id" --inc 1 --message "a.zip"
progctl finish "$id"                     # 失敗したら --status fail

progctl list                             # 実行中（stale を含む）
progctl list --all --json
progctl clean --older-than 7d
```

| コマンド | 内容 |
|---|---|
| `start --label <text> [--total N] [--unit <unit>] [--pid PID] [--id ID]` | 作業を登録し、id だけを標準出力に出す。`--id` を省略すると 8 文字の hex を採番する。`--unit` の既定は `items` |
| `update <id> [--done N \| --inc N] [--total N] [--pid PID] [--message <text>]` | 進捗を更新する。少なくとも 1 つ指定する。`--inc` は並列に呼んでも壊れない |
| `finish <id> [--status ok\|fail] [--message <text>]` | 完了・失敗として記録する。既定は `ok` |
| `get <id> [--json]` | 1 件を表示する |
| `list [--json] [--all]` | running と stale を表示する。`--all` で ok / fail も含める |
| `clean [--older-than <duration>]` | ok / fail / stale の記録を削除し、削除した id を出力する。duration は `30m`、`2h`、`7d`、`1d12h` など |

## 状態

- 保存先は `$XDG_RUNTIME_DIR/progctl/<id>.json`。この変数がなければ `/tmp/progctl-$UID/` を使います（0700、自分の所有でなければエラー）。
- `state` は `running / ok / fail / stale` のいずれかです。`stale` はファイルには書かず、読み取り時に「`running` なのに登録した pid のプロセスが存在しない」場合に変換します。PID の再利用を見分けるため、`/proc/<pid>/stat` の開始時刻（`pid_start`）も照合します。
- `--pid` を指定しない作業は stale になりません。
- ok / fail の記録への `update` / `finish` はエラーになります。stale の記録は通常どおり更新・終了できます。

### JSON

`get --json` はオブジェクト、`list --json` は配列を 1 行で出力します。値がない項目は省略せず `null` にします。時刻は UTC の RFC3339（秒単位）です。

```json
{"id":"f6b18c39","label":"dl test","state":"running","done":1,"total":3,"unit":"files","percentage":33.3,"pid":null,"pid_start":null,"message":"a.zip","started_at":"2026-12-10T20:28:36Z","updated_at":"2026-12-10T20:28:36Z","finished_at":null}
```

`percentage` は `total` があるときだけ計算します（小数第 1 位、100 で頭打ち、`total` が 0 なら 100）。

### 人間向けの出力

```
<id>  <state>  <progress>  <label>  <message>
f6b18c39  running  1/3 files (33.3%)  dl test  a.zip
big1  running  1.2 GiB/3.4 GiB (36.1%)  big
```

## 終了コード

| コード | 意味 |
|---|---|
| 0 | 成功 |
| 1 | 一般的なエラー（終わった記録の更新、既にある id など） |
| 2 | 引数の誤り |
| 3 | id が存在しない |

## ライセンス

MIT
