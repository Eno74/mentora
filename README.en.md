[한국어](README.md) · [English](README.en.md) · [简体中文](README.zh.md) · [日本語](README.ja.md)

# Mentora

A web app for studying. Upload lecture material and it writes notes on it, and you can ask an AI questions next to the original.

<p align="center">
  <a href="docs/images/study.webp"><img src="docs/images/study.webp" width="600" alt="Lecture slides on the left, notes in the middle, and a sentence selected in the slides being asked about in the AI chat on the right"></a>
</p>

It takes PDF, HWP (Korean word processor) and PowerPoint files. Notes are split by the pages of the original, so when you move through one, the other follows. Select a sentence in the material to ask about it; the answer lists the pages it is based on, and clicking one takes you there. You can also upload past exams to solve and have graded, or plan your studying around exam dates.

Only approved Google accounts can sign in, and the AI runs on each user's own API key. The material and answers in the screenshot are made up.

## Running it

You need Go 1.27.3 or later and Node.js 22.12 or later.

```sh
npm --prefix web ci
npm --prefix web run build
STUDY_PUBLIC_URL=http://localhost:8091 STUDY_ALLOWED_EMAILS=me@example.com \
STUDY_MASTER_KEY="$(openssl rand -base64 32)" go run -tags dev ./cmd/study
```

Open localhost:8091 in Chrome and enter `me@example.com` under the test login (테스트 로그인). To try it with fake answers, go to settings (설정), click "LLM API 넣기", pick `Fake (dev build)` and enter `fake-key-for-local-test` as the key. The interface is in Korean only.

The server is Go and SQLite, the frontend is React. Features are described in [docs/features.md](docs/features.md) and the structure in [docs/architecture.md](docs/architecture.md), both in Korean. [MIT](LICENSE); the code fonts are under the [OFL](web/src/fonts).
