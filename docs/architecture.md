# 구조

## 구성

```mermaid
flowchart LR
  subgraph server ["웹"]
    B[브라우저] -->|HTTPS, Cloudflare Tunnel| S[cmd/study<br>Go 서버, 컨테이너]
  end
  subgraph app ["윈도우 앱"]
    T[desktop/<br>Tauri 2 창] -->|127.0.0.1, 1회용 토큰| M[cmd/mentora<br>Go 사이드카]
  end
  S --> I[internal/*<br>study·queue·agent·llm]
  M --> I
  S -. 화면 .-> W[web/dist]
  M -. 화면 .-> W
  I --> P[LLM 제공자 API<br>사용자 키]
```

- **서버** `cmd/study`: 여러 사용자용. SQLite 하나에 사용자별로 격리해 저장하고, 작업 큐를 한 프로세스에서 돌린다. rootless Podman 컨테이너로 돈다.
- **화면** `web/`: Vite + React + TypeScript. 서버와 앱이 같은 빌드(`web/dist`)를 내준다.
- **윈도우 앱** `desktop/` + `cmd/mentora`: Tauri 2 창이 Go 백엔드를 사이드카로 띄운다. 백엔드는 서버와 같은 `internal/study` 코드를 한 사람용으로 루프백에서 돌린다. 데이터는 `%APPDATA%\Mentora`. 설치·드라이브·보안은 [desktop/README.md](../desktop/README.md).

새 기능은 `internal/`과 `web/`에 넣어 웹과 앱 둘 다에서 돌게 한다. 앱에만 있는 것은 `internal/desktop`, 서버에만 있는 것(로그인, 세션)은 `internal/study/web`에 둔다.

### 지키는 원칙

- 모델이 읽는 것(올린 자료)과 모델의 출력은 신뢰하지 않는 데이터다. 실행하지 않고 HTML로 그대로 그리지 않는다. 노트는 React 요소로 그리고 그림은 불러오지 않는다.
- 작업 종류(`agent.Kind`, `internal/study/kinds.go`)마다 쓸 수 있는 도구가 정해져 있고, 도구는 그 작업에 배정된 자료만 본다.
- 사용자 소유 데이터의 SQL은 모두 `internal/tenant`를 거쳐 사용자 ID에 묶인다. 남의 ID는 없는 ID와 똑같이 404다(`internal/study/web/isolation_test.go`).
- API 키는 저장한 뒤 화면으로 돌아가지 않고(끝 4자리만), 로그·오류 문장에 나오지 않는다. 제공자의 오류 응답 본문도 남기지 않는다. 모델 목록을 부를 때 키는 요청 본문으로 한 번만 오고, 목록 캐시에는 키의 SHA-256만 남는다.
- OpenAI 호환 서비스의 주소는 사용자 입력이라 https·443만 받고, 연결은 이름을 푼 뒤 공개 주소인지 다이얼 시점에 확인한다(`internal/publicnet`, 학교 LMS와 같은 규칙). 사설망·루프백 주소로는 연결하지 않는다.
- PDF·한글 파싱은 같은 실행 파일을 자식 프로세스로 다시 띄워 메모리·시간 상한 안에서 한다. 자식 프로세스는 `internal/child`에서만 띄운다.
- 테스트 로그인과 가짜 제공자는 `-tags dev` 빌드에만 들어간다.
- 올린 원본을 내주는 경로는 강의 화면의 PDF 뷰어용 `GET /api/materials/{id}/file` 하나다. 그 자료의 주인에게만, `application/octet-stream`·`Content-Disposition: attachment`·`CSP sandbox`로 보낸다. 브라우저가 문서로 열지 않고 화면의 pdf.js가 바이트로 받아 그린다.

## 설정 변수

값은 저장소에 두지 않는다.

| 이름 | 어디 | 메모 |
|---|---|---|
| `STUDY_PUBLIC_URL` | 서버 `server.env` | 브라우저가 접속하는 주소. 교차 출처 검사와 Google 리디렉션 주소의 기준 |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | 서버 `server.env` | Google 로그인용 웹 애플리케이션 OAuth 클라이언트 |
| `STUDY_ALLOWED_EMAILS` | 서버 `server.env` | 로그인 허용 계정(쉼표 구분). `*`는 모두, 비우면 아무도 |
| `STUDY_MASTER_KEY` 또는 `STUDY_MASTER_KEY_FILE` | 서버 | 사용자 API 키를 암호화하는 키. 둘 중 하나. 컨테이너는 `_FILE`을 쓴다 |
| `STUDY_ADDR`, `STUDY_DATA_DIR`, `STUDY_WEB_DIR` | 서버 | 대기 주소, 데이터 디렉터리, 화면 경로. 컨테이너에서는 유닛이 정한다 |
| `STUDY_CONVERT_SOCKET` | 서버 | 변환기(`study-convert`)의 소켓. 비우면 한글·PPTX를 PDF로 바꾸지 않고 글로만 둔다. 컨테이너에서는 유닛이 정한다 |
| `MENTORA_GOOGLE_CLIENT_ID`, `MENTORA_GOOGLE_CLIENT_SECRET` | 앱 빌드 환경 | 드라이브 동기화용 데스크톱 앱 OAuth 클라이언트. 없으면 드라이브만 꺼진다 |
| `STUDY_API_PROXY` | `web/` 개발 서버(`npm run dev`) | `/api`를 넘길 서버 주소. 기본 `http://localhost:8091` |
| `HARNESS_TEST_MEMORY`, `HARNESS_TEST_TASKS`, `HARNESS_TEST_SECONDS` | `scripts/test.sh` | 테스트 한도 바꾸기 |

서버 변수의 설명은 [deploy/study.env.example](../deploy/study.env.example)에 있다. Go 모듈 경로(`harness/...`)와 `HARNESS_` 접두사는 레포 이름을 바꾸기 전 것이 그대로 남아 있다.

## 폴더 구조

| 경로 | 맡은 일 |
|---|---|
| `cmd/study` | 웹 서버 실행 파일. 설정 읽기와 조립만 한다 |
| `cmd/mentora` | 윈도우 앱의 백엔드(사이드카) |
| `internal/llm` | 제공자와 무관한 모델 호출 한 번의 모양, 모델 목록, 오류 분류, 토큰 수 추정. 아래 `anthropic`, `openai`(OpenAI 호환 고정 목록과 사용자 주소 하나), `providers`(제공자 목록·기본 모델·컨텍스트 크기·주소 검사), `fake`(개발·테스트용), `llmtest` |
| `internal/publicnet` | 사용자가 넣은 주소로 나가는 연결이 공개 주소(80·443)에만 닿게 하는 다이얼 검사 |
| `internal/agent` | 에이전트 루프, 작업 종류 선언, 결과 스키마 검사, 나눠 처리한 결과 합치기 |
| `internal/queue` | SQLite 작업 큐. 동시 실행 한도, 재시작 복구 |
| `internal/tenant` | 사용자 소유 테이블의 SQL을 사용자 ID에 묶는 곳 |
| `internal/sqlitedb`, `internal/secretbox` | SQLite 열기, AES-256-GCM 암호화 |
| `internal/extract`, `internal/child` | 업로드 파일 텍스트 추출, 자식 프로세스 실행(시간·출력 상한, 프로세스 그룹 종료) |
| `internal/everytime` | 에브리타임 공유 시간표 링크 읽기(링크 검사, 요청, XML 해석) |
| `internal/study` | 학습 기능: 키, 과목·자료, 작업 종류, 자료 나누기, 작업 실행, 과목 정보(강의계획서 읽기·변경 제안·에타 시간표), 플래너, .ics. `store`는 스키마와 저장소(스키마 변경은 `store/migrations/NNN_*.sql`에 새 번호로 더한다), `planner`는 계획의 날짜 계산 |
| `internal/study/web` | HTTP: Google 로그인, 세션, CSRF, JSON API, 위젯, 화면 파일. 앱 백엔드용 데스크톱 모드 |
| `internal/desktop` | 앱 전용: 자격 증명 관리자, Google 드라이브 연결과 동기화(`gdrive`) |
| `internal/lms` | 학교 LMS 읽기: 읽기 전용 HTTP 클라이언트(학교 호스트에만 GET, 행동 주소 차단, 공개 주소만, 요청 간격), 학교 계정 로그인, ILOS·Canvas 어댑터, 레시피와 레시피를 배우는 에이전트. `lmstest`는 테스트용 가짜 LMS. 연결·동기화·암호화 보관은 `internal/study/lms*.go` |
| `web/` | 화면 |
| `desktop/` | Tauri 2 앱 껍데기, 설치 파일 빌드 |
| `deploy/podman/` | 컨테이너 이미지, Quadlet 유닛, 배포 스크립트, egress 규칙 |
| `deploy/`, `scripts/deploy.ps1` | 서버 환경변수 예시, 옛 system 유닛과 배포 스크립트(되돌리기용) |
| `scripts/test.sh` | 한도 안에서 테스트 돌리기 |
| `docs/` | `features.md`(기능별 동작), `architecture.md`(구조), `development.md`(실행과 테스트), `containers.md`(컨테이너 방식), `deploy.md`(처음 준비와 운영 메모), `study-container-cutover.md`(컨테이너로 옮긴 절차와 되돌리기), `widget-api.md`(위젯 API 계약) |
