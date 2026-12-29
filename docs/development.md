# 개발

## 로컬 개발

필요한 것: Go(`go.mod`의 버전), Node 22.12 이상. 앱까지 빌드하려면 Rust stable과 Tauri 준비물([desktop/README.md](../desktop/README.md#개발)).

웹 서버를 개발 빌드로 띄우기. Google 없이 들어가는 테스트 로그인(`POST /api/dev/login`)과 키·네트워크가 필요 없는 가짜 제공자(`fake`)가 들어간다. 루프백에서만 뜬다.

```sh
npm --prefix web ci && npm --prefix web run build
STUDY_PUBLIC_URL=http://localhost:8091 STUDY_ALLOWED_EMAILS=me@example.com \
STUDY_MASTER_KEY="$(openssl rand -base64 32)" go run -tags dev ./cmd/study
# http://localhost:8091 (Chromium 계열. Safari는 http://localhost에서 Secure 쿠키를 받지 않는다)
```

화면만 고칠 때는 위 서버를 띄워 둔 채 `npm --prefix web run dev`를 쓴다. 앱 개발 창은 `npm --prefix desktop run dev`.

## 테스트

```sh
gofmt -l .                       # 출력이 없어야 한다
go vet ./... && go vet -tags dev ./...
scripts/test.sh -race ./...
scripts/test.sh -race -tags dev ./cmd/... ./internal/...
npm --prefix web ci
npm --prefix web run compile && npm --prefix web test && npm --prefix web run lint && npm --prefix web run build
```

- **Go 테스트는 `go test`가 아니라 `scripts/test.sh`로만 돌린다**. 테스트가 자식 프로세스를 띄우므로, 잘못되면 기계가 아니라 테스트가 죽도록 메모리 3G·태스크 150·전체 600초·패키지당 2분 한도 안에 가두고, 끝난 뒤 남은 프로세스를 죽이고 실패로 알린다. 한도 없이 돌린 테스트 하나가 메모리를 다 써 다른 서비스가 죽은 적이 있다.
- systemd 사용자 관리자가 없으면 rlimit 방식으로 떨어진다. 그때 `-race`는 메모리 한도와 같이 쓸 수 없어 빼고 돌린다. 스크립트는 Linux용이다(Windows에서는 WSL).
- 제공자 구현과 Google 로그인은 로컬 테스트 서버로, 에이전트 루프와 큐는 가짜 제공자로, 드라이브는 `internal/desktop/gdrive/gdrivetest`의 가짜 Google 서버로 시험한다. 실제 제공자에 요청을 보내는 테스트는 없다.
