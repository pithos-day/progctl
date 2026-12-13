# 使い方の詳細

README の「使い方」の続き。

## 使用例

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

## 記録と状態

- 保存先は `$XDG_RUNTIME_DIR/progctl/<id>.json`。この変数がなければ `/tmp/progctl-$UID/` を使う（0700、自分の所有でなければエラー）。
- `state` は `running / ok / fail / stale` のいずれか。`stale` はファイルには書かず、読み取り時に「`running` なのに登録した pid のプロセスが存在しない」場合に変換する。PID の再利用を見分けるため、`/proc/<pid>/stat` の開始時刻（`pid_start`）も照合する。
- `--pid` を指定しない作業は stale にならない。
- ok / fail の記録への `update` / `finish` はエラーになる。stale の記録は通常どおり更新・終了できる。

## 出力形式

### JSON

`get --json` はオブジェクト、`list --json` は配列を 1 行で出力する。値がない項目は省略せず `null` にする。時刻は UTC の RFC3339（秒単位）。

```json
{"id":"f6b18c39","label":"dl test","state":"running","done":1,"total":3,"unit":"files","percentage":33.3,"eta_seconds":250,"pid":null,"pid_start":null,"message":"a.zip","started_at":"2026-12-10T20:28:36Z","updated_at":"2026-12-10T20:28:36Z","finished_at":null}
```

`percentage` は `total` があるときだけ計算する（小数第 1 位、100 で頭打ち、`total` が 0 なら 100）。

`eta_seconds` は終わるまでの残り秒数の見積もりで、`started_at` からの平均の速さ（`done` / 経過時間）が続くとして読み取るたびに計算する（ファイルには `null` で書く）。running で、`total` があり、`done` が 1 以上で、開始から 1 秒以上経っているときだけ値が入る。`done` が `total` 以上なら 0。途中で速さが変わる作業（レート制限で待つなど）では、平均に引っ張られてずれる。

### 人間向けの出力

```
<id>  <state>  <progress>  <label>  <message>
f6b18c39  running  1/3 files (33.3%, ETA 4m10s)  dl test  a.zip
big1  running  1.2 GiB/3.4 GiB (36.1%, ETA 1h02m)  big
```

## wait

`--interval`（既定 `1s`）ごとに記録を読んで、ok / fail / stale になるまで待つ。duration の書式は `clean --older-than` と同じ。

- `--timeout` を省略すると無期限に待つ。`--timeout 0` なら 1 回だけ確かめる。
- 終わったら最後の状態を 1 行で stdout に出す（`--json` なら `get --json` と同じ JSON）。timeout のときも、その時点の状態を出す。
- 終了コードが 0 以外のときは、理由を stderr にも出す。
- `--pid` を指定していない作業は stale にならないので、`finish` されるまで待ち続ける。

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
