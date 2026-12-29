[한국어](README.md) · [English](README.en.md) · [简体中文](README.zh.md) · [日本語](README.ja.md)

# Mentora

강의 자료를 올리면 정리 노트를 만들어 주고, 원문 옆에서 AI에게 물어볼 수 있는 공부용 웹 서비스.

<p align="center">
  <a href="docs/images/study.webp"><img src="docs/images/study.webp" width="600" alt="왼쪽에 강의 자료, 가운데에 정리 노트가 있고, 자료의 문장을 드래그해 오른쪽 AI 튜터에게 묻는 화면"></a>
</p>

PDF, 한글, PowerPoint 파일을 올릴 수 있다. 노트는 원문 쪽마다 나뉘어 있어서 한쪽을 넘기면 다른 쪽도 따라온다. 자료에서 문장을 드래그해 물어보면 답에 근거 쪽이 붙고, 누르면 그 쪽으로 간다. 기출문제를 올려 풀고 채점받거나, 시험 날짜에 맞춰 공부 계획을 짤 수도 있다.

허용된 Google 계정만 로그인할 수 있고, AI는 각자 넣은 API 키로 쓴다. 화면의 자료와 답변은 지어낸 예시다.

## 실행

Go 1.27.3 이상과 Node.js 22.12 이상이 필요하다.

```sh
npm --prefix web ci
npm --prefix web run build
STUDY_PUBLIC_URL=http://localhost:8091 STUDY_ALLOWED_EMAILS=me@example.com \
STUDY_MASTER_KEY="$(openssl rand -base64 32)" go run -tags dev ./cmd/study
```

Chrome으로 localhost:8091을 열고 테스트 로그인에 `me@example.com`을 넣는다. 설정의 LLM API 넣기에서 `Fake (dev build)`를 고르고 키에 `fake-key-for-local-test`를 넣으면 가짜 답으로 써 볼 수 있다.

서버는 Go와 SQLite, 화면은 React. 자세한 기능은 [docs/features.md](docs/features.md), 구조는 [docs/architecture.md](docs/architecture.md). [MIT](LICENSE), 코드 글꼴은 [OFL](web/src/fonts).
