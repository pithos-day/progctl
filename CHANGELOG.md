# Changelog

このプロジェクトの主な変更を記録します。書式は [Keep a Changelog](https://keepachangelog.com/ja/1.1.0/) に、バージョンは [Semantic Versioning](https://semver.org/lang/ja/) に従います。1.0.0 になるまでは、マイナーバージョンが上がるときに後方互換性のない変更が入ることがあります。

## [0.2.0] - 2026-12-14

### Added

- 終わるまでの残り秒数の見積もり `eta_seconds` を `get --json` / `list --json` とフックに渡す記録に追加しました。開始からの平均の速さで、読み取るたびに計算します。人間向けの出力では `(33.3%, ETA 4m10s)` のように進捗率の後ろに出します。

### Changed

- README を短くし、使い方の詳細を `docs/` に分けました。

## [0.1.0] - 2026-12-11

最初のリリースです。

### Added

- 作業の進捗を記録するコマンド `start` / `update` / `finish` を追加しました。`update --inc` は並列に呼んでも壊れません。
- 記録を確認・削除するコマンド `get` / `list` / `clean` を追加しました。`get` と `list` は `--json` で JSON を出力できます。
- 作業が ok / fail / stale になるまで待つ `wait` コマンドを追加しました。`--timeout` と `--interval` を指定でき、結果は終了コードで分かります。
- 記録を `$XDG_RUNTIME_DIR/progctl/` に保存するようにしました。この変数がなければ `/tmp/progctl-$UID/` を使います。
- `--pid` で登録したプロセスが消えると、その作業を `stale` として扱うようにしました。PID の再利用は `/proc/<pid>/stat` の開始時刻で見分けます。
- 状態が変わるたびに `${XDG_CONFIG_HOME:-~/.config}/progctl/hooks.d/` のフックを実行するようにしました。`PROGCTL_NO_HOOKS` で無効にできます。
- エラーの種類ごとに終了コードを分けました（引数の誤り、id が存在しないなど）。

[0.2.0]: https://github.com/pithos-day/progctl/releases/tag/v0.2.0
[0.1.0]: https://github.com/pithos-day/progctl/releases/tag/v0.1.0
