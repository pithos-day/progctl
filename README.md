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

progctl wait "$id" --timeout 1h          # 終わるまで待つ。ok なら終了コード 0
```

| コマンド | 内容 |
|---|---|
| `start --label <text> [--total N] [--unit <unit>] [--pid PID] [--id ID]` | 作業を登録し、id だけを標準出力に出す。`--id` を省略すると 8 文字の hex を採番する。`--unit` の既定は `items` |
| `update <id> [--done N \| --inc N] [--total N] [--pid PID] [--message <text>]` | 進捗を更新する。少なくとも 1 つ指定する。`--inc` は並列に呼んでも壊れない |
| `finish <id> [--status ok\|fail] [--message <text>]` | 完了・失敗として記録する。既定は `ok` |
| `get <id> [--json]` | 1 件を表示する |
| `list [--json] [--all]` | running と stale を表示する。`--all` で ok / fail も含める |
| `clean [--older-than <duration>]` | ok / fail / stale の記録を削除し、削除した id を出力する。duration は `30m`、`2h`、`7d`、`1d12h` など |
| `wait <id> [--timeout <duration>] [--interval <duration>] [--json]` | ok / fail / stale になるまで待ち、最後の状態を `get` と同じ形で出力する。終了コードは下の表を参照 |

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

## wait

`--interval`（既定 `1s`）ごとに記録を読んで、ok / fail / stale になるまで待ちます。duration の書式は `clean --older-than` と同じです。

- `--timeout` を省略すると無期限に待ちます。`--timeout 0` なら 1 回だけ確かめます。
- 終わったら最後の状態を 1 行で stdout に出します（`--json` なら `get --json` と同じ JSON）。timeout のときも、その時点の状態を出します。
- 終了コードが 0 以外のときは、理由を stderr にも出します。
- `--pid` を指定していない作業は stale にならないので、`finish` されるまで待ち続けます。

## フック

状態が変わるたびに、`${XDG_CONFIG_HOME:-~/.config}/progctl/hooks.d/` にある実行可能なファイルを名前順に 1 つずつ実行します。ディレクトリがなければ何もしません。実行できないファイルとディレクトリは無視します。

| 環境変数 | 内容 |
|---|---|
| `PROGCTL_EVENT` | `start` / `update` / `finish` / `clean`（`clean` は記録を削除したとき、1 件ごと） |
| `PROGCTL_ID` | 作業の id |
| `PROGCTL_STATE` | 記録の状態（`running` / `ok` / `fail` / `stale`） |

stdin には記録の JSON（`get --json` と同じ形）を渡します。`clean` のときは削除前の記録です。

```sh
#!/bin/sh
# ~/.config/progctl/hooks.d/50-notify
[ "$PROGCTL_EVENT" = finish ] || exit 0
label=$(jq -r .label)
notify-send "progctl: $PROGCTL_STATE" "$label"
```

- フックは本体と切り離して（新しいセッションで）バックグラウンドで実行し、本体は終了を待ちません。フックの失敗や遅さは、本体の終了コードと応答時間に影響しません。フックの stdout / stderr は捨て、作業ディレクトリは `/` にします。
- フックはロックを外してから実行するので、フックの中から `progctl list --json` や `progctl update` を呼べます。`update` などを呼ぶとまたフックが動くので、`PROGCTL_EVENT` で絞り込んで無限に連鎖しないようにしてください。
- 1 回の変化に対するフックは名前順に逐次実行しますが、別々の変化に対するフックは並行して動くことがあり、順番は保証しません。最新の状態が必要なら、stdin の記録よりも `progctl list --json` などで読み直してください。
- `stale` は読み取り時に判定するので、プロセスが消えて stale になった瞬間にはフックは動きません（その後の `update` / `clean` のときに、`PROGCTL_STATE=stale` として通知されます）。
- 環境変数 `PROGCTL_NO_HOOKS` を空と `0` 以外の値（`PROGCTL_NO_HOOKS=1` など）にすると、フックを実行しません。

## 終了コード

| コード | 意味 |
|---|---|
| 0 | 成功 |
| 1 | 一般的なエラー（終わった記録の更新、既にある id など） |
| 2 | 引数の誤り |
| 3 | id が存在しない（`wait` で待っている間に削除された場合も含む） |
| 4 | `wait`: 作業が fail で終わった |
| 5 | `wait`: 作業が stale になった |
| 6 | `wait`: `--timeout` までに終わらなかった |

## ライセンス

MIT
