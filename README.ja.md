[한국어](README.md) · [English](README.en.md) · [简体中文](README.zh.md) · [日本語](README.ja.md)

# Mentora

講義資料を上げるとまとめノートができ、原文の横で AI に質問できる勉強用の Web サービス。

<p align="center">
  <a href="docs/images/study.webp"><img src="docs/images/study.webp" width="600" alt="左に講義資料、中央にまとめノートがあり、資料の一文を選んで右の AI に質問している画面"></a>
</p>

PDF、韓国の HWP、PowerPoint のファイルに対応している。ノートは原文のページごとに分かれていて、片方をめくるともう片方もついてくる。資料の文を選んで質問すると、答えに根拠のページが付き、押すとそのページへ移る。過去問を上げて解いて採点してもらったり、試験日に合わせて勉強の計画を立てたりもできる。

ログインできるのは許可した Google アカウントだけで、AI は各自が入れた API キーで動く。画面の資料と答えは作りものの例。

## 実行

Go 1.27.3 以上と Node.js 22.12 以上が必要。

```sh
npm --prefix web ci
npm --prefix web run build
STUDY_PUBLIC_URL=http://localhost:8091 STUDY_ALLOWED_EMAILS=me@example.com \
STUDY_MASTER_KEY="$(openssl rand -base64 32)" go run -tags dev ./cmd/study
```

Chrome で localhost:8091 を開き、テストログイン（테스트 로그인）に `me@example.com` を入れる。設定（설정）の「LLM API 넣기」で `Fake (dev build)` を選び、キーに `fake-key-for-local-test` を入れると、偽の答えで試せる。画面は韓国語のみ。

サーバーは Go と SQLite、画面は React。機能の詳細は [docs/features.md](docs/features.md)、構成は [docs/architecture.md](docs/architecture.md)（どちらも韓国語）。[MIT](LICENSE)、コード用フォントは [OFL](web/src/fonts)。
