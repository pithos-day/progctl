# フック

状態が変わるたびに実行するフックの置き場所、渡す情報、注意点を扱う。

## 置き場所と実行順

状態が変わるたびに、`${XDG_CONFIG_HOME:-~/.config}/progctl/hooks.d/` にある実行可能なファイルを名前順に 1 つずつ実行する。ディレクトリがなければ何もしない。実行できないファイルとディレクトリは無視する。

## 環境変数と標準入力

| 環境変数 | 内容 |
|---|---|
| `PROGCTL_EVENT` | `start` / `update` / `finish` / `clean`（`clean` は記録を削除したとき、1 件ごと） |
| `PROGCTL_ID` | 作業の id |
| `PROGCTL_STATE` | 記録の状態（`running` / `ok` / `fail` / `stale`） |

stdin には記録の JSON（`get --json` から `cwd` と `note` を除いた形。`list --json` の 1 件と同じ）を渡す。`clean` のときは削除前の記録。

```sh
#!/bin/sh
# ~/.config/progctl/hooks.d/50-notify
[ "$PROGCTL_EVENT" = finish ] || exit 0
label=$(jq -r .label)
notify-send "progctl: $PROGCTL_STATE" "$label"
```

## 注意点

- フックは本体と切り離して（新しいセッションで）バックグラウンドで実行し、本体は終了を待たない。フックの失敗や遅さは、本体の終了コードと応答時間に影響しない。フックの stdout / stderr は捨て、作業ディレクトリは `/` にする。
- フックはロックを外してから実行するので、フックの中から `progctl list --json` や `progctl update` を呼べる。`update` などを呼ぶとまたフックが動くので、`PROGCTL_EVENT` で絞り込んで無限に連鎖しないようにする。
- 1 回の変化に対するフックは名前順に逐次実行するが、別々の変化に対するフックは並行して動くことがあり、順番は保証しない。最新の状態が必要なら、stdin の記録よりも `progctl list --json` などで読み直す。
- `stale` は読み取り時に判定するので、プロセスが消えて stale になった瞬間にはフックは動かない（その後の `update` / `clean` のときに、`PROGCTL_STATE=stale` として通知される）。

## 無効にする

環境変数 `PROGCTL_NO_HOOKS` を空と `0` 以外の値（`PROGCTL_NO_HOOKS=1` など）にすると、フックを実行しない。
