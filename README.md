# harness

이 저장소에는 학습 웹 서비스 study가 있다.

- **study**: 여러 사용자가 쓰는 학습 웹 서비스. 강의 자료를 올리면 하니스가 학습 노트로 정리한다. 사용자는 각자 자기 LLM API 키를 쓴다. (`cmd/study`, `web/`)
- **Mentora 윈도우 앱**: 같은 study 코드와 화면을 내 PC에서 혼자 쓰는 데스크톱 앱. 로그인과 서버 없이 데이터는 PC에, 키는 자격 증명 관리자에 두고, 원하면 Google 드라이브에 동기화한다. (`desktop/`, `cmd/mentora`, [desktop/README.md](desktop/README.md))

배포 절차는 [docs/deploy.md](docs/deploy.md)를 참고한다. 공모전 하니스(Autocontest-Harness 컨테이너)의 배포 코드는 2026-12-11에 `Eno74/contest-harness` 저장소로 옮겼다.

## 왜 별도 저장소인가 (보안 모델)

대시보드 서버는 소유자의 개인 비밀값(증권사 API 자격 증명, 메일·캘린더 토큰)을 갖고 있다. 하니스는 모르는 사람이 쓴 내용, 곧 올린 파일과 임의의 웹 페이지를 읽는다. 그 내용에는 프롬프트 인젝션이 들어 있을 수 있다. 그래서:

- study는 대시보드와 프로세스, 데이터베이스, OS 사용자, 비밀값 파일을 분리한다. 공모전 하니스는 전용 VM에서 실행한다.
- study의 에이전트는 작업 종류마다 정해진 도구만 쓴다. 올린 PDF는 별도 프로세스에서 텍스트로 바꾼다.
- 모델이 읽는 것은 모두 신뢰하지 않는 데이터다. 모델의 출력도 데이터다. 실행하지 않고, HTML로 그대로 그리지 않는다.

## 구조

| 경로 | 맡은 일 |
|---|---|
| `cmd/study` | study 서버 실행 파일. 설정 읽기와 조립만 한다 |
| `cmd/mentora` | 윈도우 앱의 백엔드(사이드카). study를 한 사람용으로 루프백에서 띄운다 |
| `internal/llm` | 제공자와 무관한 모델 호출 한 번의 모양(메시지, 도구 호출, 사용량), 오류 분류, 토큰 수 추정 |
| `internal/llm/anthropic` | Anthropic Messages API |
| `internal/llm/openai` | OpenAI 호환 Chat Completions. 이름으로 고르는 고정 목록(DeepSeek, Deploy, OpenAI, OpenRouter) |
| `internal/llm/providers` | 고를 수 있는 제공자 목록, 기본 모델, 모델별 컨텍스트 크기. 실제 제공자를 만드는 유일한 곳 |
| `internal/llm/fake` | 테스트·개발 빌드용 대본 제공자. 네트워크를 쓰지 않는다 |
| `internal/llm/llmtest` | 실제 제공자 구현을 로컬 테스트 서버에 붙이는 테스트 도우미 |
| `internal/agent` | 에이전트 루프, 작업 종류(`Kind`) 선언, 결과 스키마 검사, 나눠 처리한 결과 합치기(`Merge`), 실패 사유 문장 |
| `internal/queue` | SQLite에 저장하는 작업 큐. 전체·사용자별 동시 실행 한도, 재시작 복구 |
| `internal/tenant` | 사용자 소유 테이블의 모든 SQL에 사용자 ID를 묶는 단일 지점 |
| `internal/sqlitedb` | SQLite 파일 열기(WAL, 외래 키, 연결 1개) |
| `internal/secretbox` | 마스터 키로 하는 AES-256-GCM 암호화 |
| `internal/extract` | 업로드한 PDF·UTF-8 텍스트에서 텍스트 추출. `pdftest`는 테스트용 PDF 생성기 |
| `internal/child` | 자식 프로세스를 띄우는 유일한 곳. 시간·출력 상한, 프로세스 그룹 종료, 환경변수 차단. `childtest`는 남은 프로세스가 없는지 보는 테스트 도우미 |
| `internal/study/store` | study 스키마와 저장소. 로그인 전 단계(`Store`)와 사용자 한 명의 자료(`UserStore`) |
| `internal/study` | study의 동작: 키 저장, 과목·자료, 작업 종류 선언, 자료 나누기, 작업 실행 |
| `internal/study/web` | HTTP: Google 로그인, 세션, CSRF, JSON API, 위젯 엔드포인트, 화면 파일 제공. 데스크톱 모드(`Desktop`)는 앱의 백엔드용 |
| `internal/desktop` | 윈도우 앱 전용: 자격 증명 관리자에 둔 비밀값, Google 드라이브 연결(루프백 OAuth)과 동기화 |
| `desktop/` | Tauri 2 윈도우 앱 껍데기, 설치 파일 빌드 |
| `web/` | Vite + React + TypeScript 화면 |
| `deploy/`, `scripts/deploy.ps1` | systemd 유닛과 환경변수 예시, 배포 스크립트 |
| `deploy/podman/` | study의 Containerfile, Quadlet 유닛, 배포 설정과 스크립트 |
| `scripts/test.sh` | 테스트를 메모리·프로세스 수·시간 한도 안에서 돌리는 스크립트. 테스트는 이것으로만 돌린다 |
| `docs/` | `deploy.md`(배포 절차), `containers.md`(컨테이너 방식), `study-container-cutover.md`(study를 컨테이너로 옮기기), `widget-api.md`(위젯 엔드포인트 계약) |

## 하니스 코어

### 제공자

`llm.Provider`는 모델 호출 한 번이다. HTTP API 구현은 둘이고, 사용자가 고를 수 있는 것은 이 둘뿐이다.

- **Anthropic**: 주소는 코드의 상수다.
- **OpenAI 호환**: 주소는 `internal/llm/openai`의 고정 목록에서 이름으로만 고른다. 설정이나 사용자 입력으로 주소를 넣는 경로가 없다.

| 이름 | 기본 모델 | 요청에서 다른 점 |
|---|---|---|
| `deepseek` | `deepseek-flash` | 출력 한도 `max_tokens`. 기본이 사고 모드라 응답의 `reasoning_content`를 도구가 있는 다음 요청에 그대로 돌려보낸다(빠지면 HTTP 400) |
| `deploy` | `deepseek-ai/deepseek-v4.1-flash-1017` | Deploy(https://deploy.com)의 게이트웨이, 주소 `https://api-cdn.deploy.com/api/v1`(Deploy가 미국 밖 호출에 권하는 주소). 출력 한도 `max_completion_tokens`. 잔액이 없으면 HTTP 405로 답해 `billing`으로 분류한다 |
| `anthropic` | `claude-sonnet-5-5` | API 버전 `2026-10-21`. 사고 블록은 서명이 있어 받은 그대로 돌려보낸다 |
| `openai` | `gpt-6.2-astra` | 출력 한도 `max_completion_tokens`, 지시 메시지 역할 `developer` |
| `openrouter` | `anthropic/claude-sonnet-5.5` | `reasoning_details`를 그대로 돌려보낸다 |

공통 규칙:

- API 키는 요청 헤더에만 들어간다. HTTP 클라이언트는 리디렉션을 따르지 않는다(키가 다른 호스트로 가지 않게).
- 제공자의 오류 응답 본문은 오류나 로그에 넣지 않는다. 제공자는 오류 문장에 키 일부를 적어 보내기 때문이다. HTTP 상태, 분류(`auth`, `rate_limit`, `billing` …), 제공자의 오류 코드 토큰만 남긴다.
- 자동 재시도는 없다. 실패한 작업은 사유를 보여 주고 사용자가 다시 실행한다.
- 모델 ID는 사용자 입력이지만 JSON 본문에만 들어가고 문자 집합을 제한한다(`llm.ValidModel`).

### 에이전트 루프

작업 종류는 `agent.Kind` 선언 하나다: 지시문, 합치기 지시문, 쓸 수 있는 도구 이름(화이트리스트), 결과 스키마, 한도. 새 종류(예: 유형별 연습 문제)는 `internal/study/kinds.go`에 선언 하나를 더하는 일이다.

- 루프는 모델이 `submit_result` 도구를 스키마에 맞게 부를 때 끝난다. 그 입력이 작업의 구조화된 결과다. 맞지 않으면 이유를 돌려주고 다시 받는다.
- 화이트리스트에 없는 도구는 모델에 보여 주지 않고, 모델이 이름을 대도 실행하지 않는다. 도구 입력은 스키마 검사를 통과해야 도구에 전달된다.
- 도구는 작업마다 새로 만들어 그 작업의 범위에 묶는다. 루프는 권한 검사를 하지 않으므로 범위는 도구를 만드는 쪽 책임이다.
- 한도: 모델 호출 횟수(`MaxSteps`), 입력+출력 토큰 합(`MaxTokens`), 호출 한 번의 출력 토큰(`MaxOutputTokens`), 도구 결과 한 건의 크기(`MaxToolOutput`). 도구 결과가 한도를 넘으면 잘랐다는 표시를 붙인다.
- 취소는 `context`로 전파된다(모델 호출과 도구 실행 모두).
- 강제 도구 선택(`tool_choice`)은 쓰지 않는다. 사고 모드와 같이 쓰면 제공자마다 동작이 달라서, 마지막 단계 전에 문장으로 알린다.

### 작업 큐

- 작업은 SQLite 행이다. 상태는 `queued` → `running` → `done` 또는 `failed`(사유 코드와 문장 포함).
- 한도: 전체 동시 실행 수, 사용자별 동시 실행 수, 사용자별 미완료 작업 수.
- 재시작 안전: 프로세스가 죽을 때 실행 중이던 작업은 다음 시작 때 다시 대기열로 가고, 시작 횟수가 `MaxAttempts`에 닿았으면 `interrupted`로 실패 처리한다. `running`으로 남는 작업은 없다. 정상 종료(배포)로 끊긴 작업은 시작 횟수를 세지 않고 대기열로 돌린다.
- 큐를 도는 프로세스는 하나라고 가정한다(SQLite 파일 하나, 연결 하나).

## study

흐름: Google 로그인 → 설정에서 API 키 저장 → 과목 만들기 → 자료 올리기 → 요약 실행 → 노트 읽기.

### 사용자별 격리

- 사용자 소유 테이블(`courses`, `materials`, `provider_keys`, `api_tokens`, `jobs`)은 모두 `user_id`를 갖는다.
- 요청 처리기와 작업 도구는 `*sql.DB`를 받지 않는다. 세션에서 정해진 사용자의 `store.UserStore`만 받고, 그 안의 모든 SQL은 `tenant.DB`를 거친다. `tenant.DB`는 사용자 ID를 문장의 `?1`에 넣고, `user_id = ?1` 조건(또는 `user_id`를 `?1`로 넣는 INSERT)이 없는 문장을 실행하지 않는다. 문장 글자를 보는 검사라서 증명이 아니라 안전망이다.
- 스키마도 한 겹 더 막는다: 자료는 `(user_id, course_id)`로 과목을 가리키므로 다른 사용자의 과목 아래에 넣을 수 없다.
- 남의 ID는 "없는 ID"와 똑같이 404다. ID를 차례로 넣어 봐도 구별되지 않는다.
- 증명은 테스트다: `internal/study/web/isolation_test.go`의 `TestIsolation*`(과목·자료·작업·키·토큰·ID 추측·로그아웃 상태), `internal/study`의 `TestJobToolsReadOnlyTheJobsOwnMaterials`, `internal/study/store`의 `TestMaterialTextsComeOnlyFromTheNamedCourseOfTheUser`·`TestSchemaRefusesAMaterialInAnotherUsersCourse`, `internal/queue`의 `TestOneUserCannotSeeOrTouchAnothersJobs`, `internal/tenant`의 테스트.

### 로그인과 요청 보호

- Google 로그인(OAuth 인가 코드, state·PKCE). 범위는 `openid email`뿐이고 Google 토큰은 저장하지 않는다.
- 허용 목록 `STUDY_ALLOWED_EMAILS`에 있는 계정만 로그인한다. `*`는 모두 허용, 비우면 아무도 못 들어온다. 목록에서 빠진 계정은 세션이 남아 있어도 다음 요청부터 거부된다.
- 세션은 서버에 있다(쿠키 값의 SHA-256만 저장). 쿠키는 `__Host-study_session`, `Secure`·`HttpOnly`·`SameSite=Lax`, 30일(쓰는 동안 연장, 최대 90일).
- 상태를 바꾸는 요청은 두 가지를 통과해야 한다: ① `Origin`이 `STUDY_PUBLIC_URL`과 같거나, `Origin`이 없으면 `Sec-Fetch-Site: same-origin`. 둘 다 없으면 거부. ② 세션에 묶인 CSRF 토큰 헤더(`X-CSRF-Token`).
- 모든 응답에 CSP(`default-src 'self'`, 인라인 스크립트·외부 출처 없음), `X-Frame-Options: DENY`, `nosniff`를 붙인다.

### API 키 (각자 가져오기)

- 제공자마다 키 하나. `PUT /api/keys/{provider}`로 저장·교체, `DELETE`로 삭제.
- 저장 전에 AES-256-GCM으로 암호화한다. 마스터 키는 환경변수(`STUDY_MASTER_KEY`)나 파일(`STUDY_MASTER_KEY_FILE`)에서 오고 데이터베이스에는 없다. 암호문은 `provider_keys:<user_id>:<provider>`에 묶여 있어 다른 사용자의 행으로 옮기면 열리지 않는다.
- 저장한 뒤 키는 브라우저로 돌아가지 않는다. 제공자, 모델 ID, 끝 4자리만 보인다(끝 4자리는 평문 열 `last4`에 따로 둔다). 키를 읽는 코드 경로는 작업 실행 하나뿐이다.
- 키는 로그와 오류 문장에 나오지 않는다(`TestFailedProviderCallDoesNotLeakTheKey`, `TestStoredKeyIsNotRecoverableWithoutTheMasterKey`).

### 자료

- PDF(20MB, 500쪽)와 UTF-8 텍스트·Markdown(2MB). 파일 하나에서 꺼내는 텍스트는 200만 자까지, 과목당 자료 50개, 계정당 원본 합계 1GB.
- 종류는 이름이 아니라 **내용**으로 정한다(`%PDF-` 머리, 아니면 UTF-8 텍스트인지).
- 원본은 `data/materials/` 아래에 무작위 이름(128비트)으로 둔다. 웹 루트 밖이고 이 디렉터리를 내주는 경로가 없다.
- PDF 텍스트 추출은 외부 프로그램 없이 Go 라이브러리(`github.com/ledongthuc/pdf`)로 한다. 다만 **같은 실행 파일을 자식 프로세스로 다시 띄워** 그 안에서 파싱한다. 남이 만든 PDF는 파서를 무한 루프나 거대한 메모리 할당으로 몰 수 있고(교차 참조표가 자기 자신을 가리키는 파일, 객체 수를 40억으로 적은 파일을 테스트에 넣었다), 고루틴은 죽일 수 없지만 프로세스는 메모리 상한을 걸고 시간이 되면 죽일 수 있기 때문이다. 자식은 파일을 표준 입력으로만 받고, 환경변수는 "파서로 띄웠다"는 표식 하나뿐이다(아래 '자식 프로세스와 테스트 한도').
- 텍스트가 없는 PDF(스캔한 이미지), 글자를 되찾을 수 없는 글꼴만 있는 PDF는 **올릴 때** 거부하고 이유를 말한다. 빈 노트가 만들어지는 일은 없다.

### 요약 작업

- 작업 종류는 지금 `summary` 하나다. 도구는 `list_materials`와 `read_materials` 둘뿐이고, 그 실행 한 번에 배정된 텍스트만 들고 있다(데이터베이스 핸들도 사용자 ID도 없다). 결과 저장은 루프가 받은 `submit_result`를 큐가 그 작업 행에 쓰는 것이다.
- **자료가 모델 컨텍스트보다 길면 자르지 않고 나눠서 합친다.** 자료를 순서대로 부분으로 나누고(쪽 표시 → 빈 줄 → 줄 → 낱말 순으로 가까운 경계에서 자른다), 부분마다 루프를 한 번 돌린 뒤, `agent.Merge`가 부분 노트를 하나로 합친다. 부분 노트가 한 번에 안 들어가면 묶음으로 합치고 다시 합친다. 부분들은 모든 글자를 정확히 한 번씩 덮는다(`TestPlanCoversEveryCharacterOnceWithinTheBudget`, `TestLongMaterialsAreSplitAcrossRunsAndMerged`).
- 부분 크기는 `min((컨텍스트 − 출력 한도 − 8천) / 2, 10만)` 추정 토큰이다. 토크나이저 없이 넉넉하게 어림하므로(`llm.EstimateTokens`) 절반만 쓴다. 표에 없는 모델 ID는 컨텍스트 12만 8천으로 계획한다.
- 한 작업이 다루는 자료는 추정 100만 토큰까지다. 넘으면 시작할 때 거부한다(자르지 않는다).
- 화면은 대기 중·실행 중·완료·실패를 보여 주고, 실패에는 사유를 적는다(키 거부, 사용량 제한, 잔액 부족, 모델 ID 없음 등). 사유 문장은 서버가 고정해 둔 코드에서 화면이 고른 것이고 제공자의 문장이 아니다.
- 노트는 Markdown으로 그린다. HTML 문자열을 만들지 않고 React 요소로 바꾸므로 노트 안의 태그는 글자로 보인다. 그림은 아예 불러오지 않고(그림 주소는 노트 내용을 밖으로 내보내는 길이 된다), 링크는 `http(s)` 절대 주소만 남긴다(`web/src/lib/Notes.test.tsx`).

### 위젯 엔드포인트

`GET /api/widget/recent`은 한 사용자의 최근 노트 제목을 돌려주는 읽기 전용 JSON이다. 사용자가 설정 화면에서 만들고 폐기하는 토큰으로 인증한다. 계약은 `docs/widget-api.md`. 대시보드 쪽은 건드리지 않았다.

### 개발 빌드

`-tags dev`로 빌드하면 두 가지가 더 들어간다: Google 없이 허용 목록의 주소로 들어가는 **테스트 로그인**(`POST /api/dev/login`)과, 키도 네트워크도 필요 없는 **가짜 제공자**(`fake`).

```sh
npm --prefix web ci && npm --prefix web run build
STUDY_PUBLIC_URL=http://localhost:8091 STUDY_ALLOWED_EMAILS=me@example.com \
STUDY_MASTER_KEY="$(openssl rand -base64 32)" go run -tags dev ./cmd/study
# http://localhost:8091 (Chromium 계열 브라우저. Safari는 http://localhost에서 Secure 쿠키를 받지 않는다)
```

운영 빌드에서 이것을 켤 방법은 없다. 설정이 아니라 **컴파일 여부**이기 때문이다.

- 두 기능의 코드는 `//go:build dev` 파일에만 있다(`internal/study/web/dev.go`, `cmd/study/dev.go`). 태그 없이 빌드한 실행 파일에는 그 경로도 가짜 제공자도 들어 있지 않다.
- CI가 매번 확인한다: 태그 없는 실행 파일에 `api/dev/login` 문자열이 없고, 의존성에 `internal/llm/fake`가 없다. 태그 없는 테스트(`TestDevLoginDoesNotExistInANormalBuild`)는 그 경로가 404인지 본다.
- `scripts/deploy.ps1`은 태그 없이 빌드하고, 테스트 로그인 경로가 든 실행 파일이면 올리지 않고 멈춘다.
- 개발 빌드 자체도 loopback 주소에서만 뜨고, 테스트 로그인은 같은 기기에서 직접 온 요청만 받는다(터널이나 프록시가 붙인 헤더, 공개 호스트 이름이 있으면 404).

## 자식 프로세스와 테스트 한도

### 2026-11-25에 있었던 일

`go test -race -tags dev ./internal/contest/` 한 번이 `contest.test` 프로세스를 394개(16.6GB)까지 만들어 ser8의 메모리 27GB와 스왑을 채웠고, OOM killer가 사용자 systemd 관리자와 대시보드의 Cloudflare 터널, vaultwarden을 죽였다.

원인: 문서 파서는 같은 실행 파일을 다시 띄운 자식에서 돈다. 그 자식이 파서 노릇을 하려면 실행 파일이 `main`(테스트는 `TestMain`) 맨 앞에서 함수 하나를 불러야 했는데, `internal/contest`의 테스트에는 그 호출이 없었다. 파서로 띄운 `contest.test`는 모르는 인자를 무시하고 **테스트 전체를 다시 돌렸고**, 그 테스트들이 첨부 문서마다 또 파서를 띄웠다. 깊이에 끝이 없었다. 시간 제한은 직계 자식만 죽였고 그 아래는 남았다.

### 지금 막는 것

코드:

1. 파서인지 아닌지는 `internal/extract`가 초기화될 때 환경변수 표식(`HARNESS_EXTRACT_WORKER`)으로 정한다. 파서를 띄울 수 있는 실행 파일은 모두 이 패키지를 링크하므로, `main`·플래그·테스트보다 먼저 빠짐없이 적용된다. 불러야 하는 함수가 없으니 빠뜨릴 수 없다(`TestProcessStartedAsAWorkerNeverRunsTheTests`).
2. 표식을 가진 프로세스는 파서를 띄우지 못한다(`TestProcessWithTheWorkerMarkStartsNoWorker`). 1이 언젠가 깨져도 자식은 한 단계에서 끝난다.
3. 자식 프로세스는 `internal/child` 한 곳에서만 띄운다: 시간 제한이 필수이고, 시간이 되거나 호출이 취소되면 프로세스 그룹 전체를 SIGKILL하며, 끝난 프로그램이 남긴 프로세스도 죽이고, 부모가 먼저 죽으면 자식도 죽는다(Linux `PDEATHSIG`). 입력은 일반 파일 또는 빈 입력이고 출력에는 상한이 있다(`TestHangingProgramIsKilledAtTheDeadlineWithWhatItStarted`, `TestWhatAProgramLeavesBehindIsKilled`, `TestOutputPastTheLimitEndsTheProgram`).

실행 환경:

- **테스트는 `scripts/test.sh`로만 돌린다.** 컴파일을 먼저 따로 하고(저장소의 코드는 실행되지 않는다), 테스트 실행은 한도 안에 가둔다. systemd 사용자 관리자가 있으면 scope(cgroup)의 `MemoryMax=3G`·`TasksMax=150`, 없으면 rlimit(프로세스당 주소 공간 3G, 이 사용자의 태스크 수를 시작 시점 + 150으로 제한)이고, 어느 쪽이든 전체 600초와 패키지당 `-timeout 2m`이다. 끝난 뒤 테스트 바이너리로 도는 프로세스가 남아 있으면 죽이고 실패로 보고한다. 한도는 환경변수(`HARNESS_TEST_MEMORY`, `HARNESS_TEST_TASKS`, `HARNESS_TEST_SECONDS`)로 바꾼다.
- CI도 같은 스크립트를 쓴다.
- 운영 유닛은 `MemoryMax`와 `TasksMax`로 자원을 제한한다.

rlimit 방식의 한계: 메모리 한도가 실행 전체가 아니라 프로세스 하나의 주소 공간이고, `-race`는 주소 공간 한도와 같이 쓸 수 없어 그때는 태스크 수와 시간 한도만 남는다.

## 기술 스택

대시보드와 같게 맞췄다: Go(`net/http`, 표준 라이브러리 우선), SQLite(`modernc.org/sqlite`, cgo 없음), Vite + React + TypeScript, Biome, Vitest, GitHub Actions, systemd + `scripts/deploy.ps1`.

대시보드와 다른 점:

| 다른 점 | 이유 |
|---|---|
| 패키지를 `internal/` 아래에 관심사별로 나눔 (대시보드는 `cmd/server` 한 패키지) | 사용자 격리·키 암호화 같은 경계를 패키지 경계로 강제하려고 |
| CSRF 검사가 `Host` 헤더가 아니라 설정한 공개 주소와 비교하고, 세션별 토큰 헤더를 추가로 요구 | 여러 사용자의 자료가 있는 서비스라 한 겹 더 둠. `Origin`도 fetch 메타데이터도 없는 쓰기 요청은 받지 않는다 |
| 허용 목록이 새 계정뿐 아니라 로그인 전체와 기존 세션에 적용됨 | "모두에게 열기 전" 단계에서 목록에서 빼면 바로 막혀야 한다 |
| tailnet 주소가 아니라 `127.0.0.1`에서 대기 | 터널이 같은 호스트에서 붙으면 충분하고, tailnet에 노출할 이유가 없다 |
| 오류 응답이 `{code, message}` JSON (대시보드는 평문) | 화면이 사유별 안내문을 고르려면 고정된 코드가 필요하다 |
| systemd 유닛을 저장소에 두고 격리 옵션을 걸음 | 남의 파일을 읽는 서비스라 프로세스가 볼 수 있는 파일과 주소를 유닛에서 줄였다 |
| CI가 `main` 푸시와 PR에서만 돌고 테스트에 `-race` | 같은 검사가 두 번 도는 것을 피함. 큐와 루프가 고루틴을 쓴다 |
| 테스트를 `go test`가 아니라 `scripts/test.sh`로 실행(CI 포함) | 테스트가 프로세스를 띄운다. 잘못됐을 때 기계가 아니라 테스트가 죽게 한다('자식 프로세스와 테스트 한도') |
| 의존성 추가: `github.com/ledongthuc/pdf`, `react-markdown`, `remark-gfm` | PDF 텍스트 추출, Markdown 표시. 직접 만들 일이 아니다 |
| 서비스 워커·오프라인 캐시 없음, DB 자동 백업 없음 | 이 흐름에 필요하지 않다. 백업은 `docs/deploy.md` 운영 메모 참고 |

## 로컬 검증

```sh
gofmt -l .                       # 출력이 없어야 한다
go vet ./... && go vet -tags dev ./...
scripts/test.sh -race ./...
scripts/test.sh -race -tags dev ./cmd/... ./internal/...
npm --prefix web ci
npm --prefix web run compile && npm --prefix web test && npm --prefix web run lint && npm --prefix web run build
```

`go test`를 직접 부르지 않는다. `scripts/test.sh`가 같은 인자를 받아 한도 안에서 돌린다(위 '자식 프로세스와 테스트 한도'). 다른 서비스가 같이 도는 기계에서 systemd 사용자 관리자가 없으면 `-race`를 빼고 돌려야 메모리 한도가 걸린다. 스크립트는 Linux용이다(Windows에서는 WSL).

제공자 구현과 Google 로그인은 로컬 테스트 서버로, 루프와 큐는 대본 제공자로 검사한다.

## 소유자가 바꾸고 싶을 수 있는 결정

| 결정 | 지금 값 | 어디 |
|---|---|---|
| 데이터베이스 | SQLite 파일 하나, 연결 하나, 프로세스 하나 | `internal/sqlitedb` |
| 제공자 목록과 기본 모델 | DeepSeek(`deepseek-flash`), Deploy(`deepseek-ai/deepseek-v4.1-flash-1017`), Anthropic, OpenAI, OpenRouter | `internal/llm/providers`, `internal/llm/openai` |
| 동시 실행 | 전체 3, 사용자당 1, 사용자당 미완료 5, 작업 30분, 중단 시 1회 재시도 | `cmd/study/main.go` |
| 올리기 한도 | PDF 20MB·500쪽, 텍스트 2MB, 200만 자, 과목당 50개, 계정당 1GB, 10분에 30회 | `internal/study/study.go`, `store.go`, `web/server.go` |
| 작업 크기 | 부분 10만 추정 토큰, 작업 100만 추정 토큰·실제 500만 토큰, 호출당 출력 3만 2천 | `internal/study/plan.go`, `jobs.go`, `kinds.go` |
| 계정 한도 | 과목 100, 위젯 토큰 10 | `internal/study/store/store.go` |
| 세션 | 30일, 연장 최대 90일 | `internal/study/web/auth.go` |
| 제공자 오류 재시도 | 없음 | `internal/agent` |
| PDF 파서 | `ledongthuc/pdf`, 자식 프로세스에서 메모리 768MB·CPU 30초·전체 45초 | `internal/extract` |
| 스캔 PDF | 거부(OCR 없음) | `internal/extract` |
| 텍스트 인코딩 | 올린 텍스트 파일은 UTF-8만. | `internal/extract` |
| 테스트 한도 | 메모리 3G, 태스크 150, 전체 600초, 패키지당 2분 | `scripts/test.sh` |

## 알려진 한계

- PDF 2.0 머리(`%PDF-2.`)인 파일은 파서가 받지 않아 "읽을 수 없음"으로 거부된다.
- PDF에서 낱말 사이 간격과 줄바꿈은 어림으로 복원한다. 다단 편집이나 표는 읽는 순서가 섞일 수 있다.
- 큰 글꼴 매핑을 가진 PDF는 추출이 느릴 수 있다(라이브러리가 글자마다 표를 훑는다). 시간 안에 못 끝나면 "읽을 수 없음"이다.

## 실제로 확인하지 못한 것

- **실제 LLM 호출**: 어떤 제공자에도 실제 요청을 보낸 적이 없다(키 없음). DeepSeek·Deploy·Anthropic·OpenAI·OpenRouter 요청·응답 형식은 2026-11-25의 공식 문서를 따랐고 테스트 서버로만 확인했다. DeepSeek의 오류 응답 본문 형식은 문서에 없어 HTTP 상태만으로 분류한다. Deploy에 대해 확인하지 못한 것: 실제 주소와 키 인증, 도구 호출과 `reasoning_content`를 돌려보내는 여러 차례 대화, GLM의 `reasoning` 필드를 돌려보내지 않아도 되는지. 실제 모델이 `list_materials` → `read_materials` → `submit_result` 순서를 지시문대로 따르는지, 노트의 품질이 어떤지는 모른다.
- **Google 로그인**: 실제 Google로 해 본 적이 없다(OAuth 클라이언트 없음). 흐름은 Google을 흉내 낸 테스트 서버로 확인했다.
- **배포 스크립트**: PowerShell을 통한 study 배포는 로컬에서 검증하지 않았다.
- **테스트 한도에 실제로 걸리는 경우**: `scripts/test.sh`의 scope(cgroup) 방식은 CI의 runner에서만 돌았고(이 기기에는 systemd 사용자 관리자가 떠 있지 않아 rlimit 방식으로 돌렸다), 그 한도에 걸려 죽는 상황은 일부러 만들어 보지 않았다. rlimit 방식의 태스크 한도는 이 기기에서 `sleep` 400개를 띄워 보아 한도 근처(133개)에서 막히는 것을 확인했다.
- **브라우저**: 화면은 Chromium에서만 끝까지 눌러 봤다(데스크톱 폭과 390px 폭).
