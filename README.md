# progctl

バックグラウンドで動く長い作業（複数ファイルのダウンロードなど）の進捗を記録し、他のプロセスやエージェントから確認できるようにする CLI。Linux 専用。
外部への依存はなく、`--pid` で登録したプロセスが消えた作業は `stale` として見分けられる。
詳しくは[ドキュメント](docs/README.md)を参照。

## インストール

必要なもの: Go 1.24 以上。

```sh
go install github.com/pithos-day/progctl@latest
```

## 使い方

```sh
progctl <コマンド> [オプション] [<id>]
```

| コマンド | 説明 |
|---|---|
| `start --label <text> [--total N] [--unit <unit>] [--pid PID] [--id ID] [--note <text>]` | 作業を登録し、id だけを出力する（`--unit` 既定 `items`、`--id` 省略時は 8 文字の hex） |
| `update <id> [--done N \| --inc N] [--total N] [--pid PID] [--message <text>] [--note <text>]` | 進捗を更新する。少なくとも 1 つ指定する。`--inc` は並列に呼んでも壊れない |
| `finish <id> [--status ok\|fail] [--message <text>]` | 完了・失敗として記録する（既定 `ok`） |
| `get <id> [--json]` | 1 件を表示する。`start` した作業ディレクトリ（`cwd`）とメモ（`note`）も出す |
| `list [--json] [--all]` | running と stale を表示する。`--all` で ok / fail も含める |
| `clean [--older-than <duration>]` | ok / fail / stale の記録を削除し、削除した id を出力する |
| `wait <id> [--timeout <duration>] [--interval <duration>] [--json]` | ok / fail / stale になるまで待ち、最後の状態を出力する（`--interval` 既定 `1s`）。詳しくは [docs/usage.md](docs/usage.md#wait) |

- duration は `30m`、`2h`、`7d`、`1d12h` のように書く
- 記録は `$XDG_RUNTIME_DIR/progctl/` に保存する。詳しくは [docs/usage.md](docs/usage.md#記録と状態)
- `--json` の形と人間向けの出力の形。詳しくは [docs/usage.md](docs/usage.md#出力形式)
- `--note` は作業の文脈を残すメモで、`get` だけが出す。詳しくは [docs/usage.md](docs/usage.md#cwd-と-note)
- 終了コードはエラーの種類ごとに分かれる。詳しくは [docs/usage.md](docs/usage.md#終了コード)
- 状態が変わるたびにフックを実行できる。詳しくは [docs/hooks.md](docs/hooks.md#置き場所と実行順)

例:

```sh
id=$(progctl start --label "dataset download" --total 3 --unit files)  # 登録して id を受け取る
progctl update "$id" --inc 1 --message "a.zip"   # 1 件進める
progctl finish "$id"                             # 完了にする（失敗なら --status fail）
progctl list --all --json                        # 終わった作業も含めて JSON で一覧する
progctl wait "$id" --timeout 1h                  # 終わるまで待つ。ok なら終了コード 0
```

## 開発

```sh
go test ./...
```

## ライセンス

MIT
