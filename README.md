# harness

하니스(도구가 고정된 LLM 에이전트 루프) 하나를 같이 쓰는 두 프로그램의 저장소.

- **study**: 여러 사용자가 쓰는 학습 웹 서비스. 강의 자료를 올리면 하니스가 학습 노트로 정리한다. 사용자는 각자 자기 LLM API 키를 쓴다. (`cmd/study`, `web/`)
- **contest-runner**: 소유자 한 명을 위한 백그라운드 실행기. 대시보드(`Eno74/dashboard`, 별도 저장소·별도 프로세스)에서 소유자가 요청한 공모전의 공고 페이지를 읽어 요약과 초안을 만들고 대시보드에 HTTP로 넘긴다. 한 번 돌고 끝나며 systemd 타이머가 부른다. (`cmd/contest-runner`)

배포는 하지 않은 상태다. 소유자가 할 일은 `docs/deploy.md`에 있다.

## 왜 별도 저장소인가 (보안 모델)

대시보드 서버는 소유자의 개인 비밀값(증권사 API 자격 증명, 메일·캘린더 토큰)을 갖고 있다. 하니스는 모르는 사람이 쓴 내용, 곧 올린 파일과 임의의 웹 페이지를 읽는다. 그 내용에는 프롬프트 인젝션이 들어 있을 수 있다. 그래서:

- 이 저장소의 어떤 것도 대시보드와 프로세스, 데이터베이스, OS 사용자, 비밀값 파일을 같이 쓰지 않는다. 대시보드의 `server.env`를 읽지 않고 대시보드 코드를 import하지 않는다. systemd 유닛은 다른 홈 디렉터리를 보이지 않게 하고 tailnet 대역으로 나가는 패킷을 막는다(`deploy/study.service`, `deploy/contest-runner.service`).
- 하니스는 프로세스 안에서 도는 에이전트 루프이고 도구 목록은 작업 종류마다 고정이다. 셸 도구, 임의 파일 읽기, 임의 네트워크 도구는 없다.
- 모델이 읽는 것은 모두 신뢰하지 않는 데이터다. 모델의 출력도 데이터다. 실행하지 않고, HTML로 그대로 그리지 않는다.
- study는 모델에 텍스트만 보낸다(파일·이미지 입력 없음). PDF는 서버에서 텍스트로 바꾼다. contest-runner는 공고의 그림만 Claude 백엔드에 그대로 넘기고, 문서는 텍스트로 바꿔 넘긴다.
- contest-runner가 웹에서 가져오는 것은 모두 SSRF 방어가 걸린 하나의 fetcher(`internal/safefetch`)를 지난다. 모델(Claude Code CLI 포함)은 스스로 아무것도 가져오지 못한다.
- 이 저장소가 띄우는 프로세스는 두 가지뿐이고(문서 파서로 다시 띄우는 자기 자신, Claude Code CLI) 둘 다 `internal/child` 하나를 지난다: 시간 제한, 끝나면 프로세스 그룹째 종료, 넘겨 준 환경변수만, 크기가 정해진 입력, 출력 상한.

## 구조

| 경로 | 맡은 일 |
|---|---|
| `cmd/study` | study 서버 실행 파일. 설정 읽기와 조립만 한다 |
| `cmd/contest-runner` | contest-runner 실행 파일. 설정 읽기와 조립만 한다 |
| `internal/llm` | 제공자와 무관한 모델 호출 한 번의 모양(메시지, 도구 호출, 사용량), 오류 분류, 토큰 수 추정 |
| `internal/llm/anthropic` | Anthropic Messages API |
| `internal/llm/openai` | OpenAI 호환 Chat Completions. 이름으로 고르는 고정 목록(DeepSeek, Deploy, OpenAI, OpenRouter) |
| `internal/llm/providers` | 고를 수 있는 제공자 목록, 기본 모델, 모델별 컨텍스트 크기와 그림을 보내는 모델. 실제 제공자를 만드는 유일한 곳 |
| `internal/llm/claudecli` | Claude Code CLI를 도구 없이 모델로만 쓰는 제공자(contest-runner 전용) |
| `internal/llm/fake` | 테스트·개발 빌드용 대본 제공자. 네트워크를 쓰지 않는다 |
| `internal/llm/llmtest` | 실제 제공자 구현을 로컬 테스트 서버에 붙이는 테스트 도우미 |
| `internal/agent` | 에이전트 루프, 작업 종류(`Kind`) 선언, 결과 스키마 검사, 나눠 처리한 결과 합치기(`Merge`), 실패 사유 문장 |
| `internal/queue` | SQLite에 저장하는 작업 큐. 전체·사용자별 동시 실행 한도, 재시작 복구 |
| `internal/tenant` | 사용자 소유 테이블의 모든 SQL에 사용자 ID를 묶는 단일 지점 |
| `internal/sqlitedb` | SQLite 파일 열기(WAL, 외래 키, 연결 1개) |
| `internal/secretbox` | 마스터 키로 하는 AES-256-GCM 암호화 |
| `internal/extract` | 파일 종류 판별(내용 기준)과 PDF·HWP·HWPX·HTML·텍스트에서 텍스트 꺼내기. `pdftest`·`hwptest`는 테스트용 문서 생성기 |
| `internal/child` | 자식 프로세스를 띄우는 유일한 곳. 시간·출력 상한, 프로세스 그룹 종료, 환경변수 차단. `childtest`는 남은 프로세스가 없는지 보는 테스트 도우미 |
| `internal/safefetch` | 공개 웹 주소만 가져오는 fetcher(SSRF 방어, 크기·시간·횟수 상한) |
| `internal/contest` | contest-runner의 동작: 대시보드 API 클라이언트, 공고·그림·첨부 읽기, brief 작업 종류, 백엔드 전환, 상태 보고 |
| `internal/study/store` | study 스키마와 저장소. 로그인 전 단계(`Store`)와 사용자 한 명의 자료(`UserStore`) |
| `internal/study` | study의 동작: 키 저장, 과목·자료, 작업 종류 선언, 자료 나누기, 작업 실행 |
| `internal/study/web` | HTTP: Google 로그인, 세션, CSRF, JSON API, 위젯 엔드포인트, 화면 파일 제공 |
| `web/` | Vite + React + TypeScript 화면 |
| `deploy/`, `scripts/deploy.ps1` | systemd 유닛·타이머, 환경변수 예시, 배포 스크립트 |
| `deploy/podman/` | 컨테이너로 도는 서비스: 서비스마다 Containerfile·Quadlet 유닛·배포 설정, 배포 스크립트 `deploy.sh`, apps 계정의 egress 규칙. `contest-harness/`는 contest-runner의 뒤를 이을 Autocontest-Harness 컨테이너로, ser8이 아니라 전용 VM에서 돈다: VM 준비 스크립트 `setup.sh`와 그 VM의 egress 규칙이 같이 있다 |
| `scripts/test.sh` | 테스트를 메모리·프로세스 수·시간 한도 안에서 돌리는 스크립트. 테스트는 이것으로만 돌린다 |
| `docs/` | `deploy.md`(배포 절차), `containers.md`(컨테이너 방식), `study-container-cutover.md`(study를 컨테이너로 옮기기), `contest-harness.md`(Autocontest-Harness 컨테이너: 전용 VM, 격리, 배포, 로그인, 옮기기), `widget-api.md`(위젯 엔드포인트 계약) |

## 하니스 코어

### 제공자

`llm.Provider`는 모델 호출 한 번이다. HTTP API 구현은 둘이고, 사용자가 고를 수 있는 것은 이 둘뿐이다.

- **Anthropic**: 주소는 코드의 상수다.
- **OpenAI 호환**: 주소는 `internal/llm/openai`의 고정 목록에서 이름으로만 고른다. 설정이나 사용자 입력으로 주소를 넣는 경로가 없다.

세 번째 구현 `claudecli`는 contest-runner만 쓴다(아래 contest-runner 절). study에서는 고를 수 없다.

| 이름 | 기본 모델 | 요청에서 다른 점 |
|---|---|---|
| `deepseek` | `deepseek-flash` | 출력 한도 `max_tokens`. 기본이 사고 모드라 응답의 `reasoning_content`를 도구가 있는 다음 요청에 그대로 돌려보낸다(빠지면 HTTP 400) |
| `deploy` | `deepseek-ai/deepseek-v4.1-flash-1017` | Deploy(https://deploy.com)의 게이트웨이, 주소 `https://api-cdn.deploy.com/api/v1`(Deploy가 미국 밖 호출에 권하는 주소). 출력 한도 `max_completion_tokens`. `deepseek-ai/deepseek-v4.1-flash-1017`과 `zai-org/glm-5.3-flash`(둘 다 100만 토큰)는 그림을 받아 `image_url`(base64 data URI)로 보낸다. 잔액이 없으면 HTTP 405로 답해 `billing`으로 분류한다 |
| `anthropic` | `claude-sonnet-5-5` | API 버전 `2026-10-21`. 사고 블록은 서명이 있어 받은 그대로 돌려보낸다 |
| `openai` | `gpt-6.2-astra` | 출력 한도 `max_completion_tokens`, 지시 메시지 역할 `developer` |
| `openrouter` | `anthropic/claude-sonnet-5.5` | `reasoning_details`를 그대로 돌려보낸다 |

공통 규칙:

- API 키는 요청 헤더에만 들어간다. HTTP 클라이언트는 리디렉션을 따르지 않는다(키가 다른 호스트로 가지 않게).
- 제공자의 오류 응답 본문은 오류나 로그에 넣지 않는다. 제공자는 오류 문장에 키 일부를 적어 보내기 때문이다. HTTP 상태, 분류(`auth`, `rate_limit`, `billing` …), 제공자의 오류 코드 토큰만 남긴다.
- 자동 재시도는 없다. 실패한 작업은 사유를 보여 주고 사용자가 다시 실행한다.
- 모델 ID는 사용자 입력이지만 JSON 본문에만 들어가고 문자 집합을 제한한다(`llm.ValidModel`).
- 그림이 든 요청은 그림을 받는 구현만 받는다: `claudecli`와 `deploy`. 나머지 HTTP 제공자는 그림을 조용히 버리지 않고 요청을 거부한다(`images_not_supported`). 어느 모델에 그림을 보낼지는 `providers.Info.ReadsImages`가 정한다(목록에 없는 모델에는 보내지 않는다).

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

## contest-runner

흐름: systemd 타이머 → 대시보드에서 brief를 기다리는 공모전 목록 → 공모전마다 공고 페이지·그림·첨부 문서 읽기 → 모델이 brief와 첫 초안 작성 → 대시보드에 저장 → 상태 보고 → 종료.

- **어디에도 제출하지 않는다.** 러너가 쓰기 요청을 보내는 곳은 대시보드의 두 엔드포인트(`PUT /api/runner/briefs`, `PUT /api/runner/status`)뿐이고, 웹으로 나가는 요청은 GET뿐이다. 모델이 쓸 수 있는 도구는 `fetch_page`(공개 웹 페이지 한 장의 텍스트를 러너에게 부탁) 하나와 결과 제출(`submit_result`)이다.
- 대시보드 계약은 `Eno74/dashboard`의 `docs/contest-runner-api.md`다(bearer 토큰, 세 엔드포인트). 토큰은 설정한 대시보드 주소에만 보낸다: 리디렉션을 따르지 않고 프록시를 쓰지 않는다. 401·404는 설정 문제로 보고 멈추고, 400은 같은 본문을 다시 보내지 않으며, 500과 연결 오류만 다음 실행에서 다시 시도한다.
- brief는 한국어로 쓴다. `sourceUrls`는 모델이 적은 것이 아니라 fetcher가 실제로 응답을 받은 주소다.

### 가져오기 (SSRF 방어)

공고 주소, 그림, 첨부, 모델이 `fetch_page`로 부탁한 주소가 모두 같은 `safefetch.Fetcher`를 지난다.

- `http`·`https`만, 포트 80·443만, 주소에 계정 정보(`user@`)가 없어야 한다.
- 호스트 이름을 직접 풀고, 나온 주소가 **하나라도** 공개 주소가 아니면 거부한다: loopback, 사설 대역, link-local(클라우드 메타데이터 `169.254.169.254` 포함), CGNAT `100.64.0.0/10`(대시보드가 있는 tailnet), IPv6 ULA·link-local, IPv4를 품은 IPv6(IPv4-mapped, NAT64, 6to4, Teredo), 문서용·예약 대역.
- 검사한 바로 그 주소로 연결한다. 이름을 다시 풀지 않으므로 검사 때와 연결 때 다른 답을 주는 이름(DNS rebinding)이 통하지 않는다. 소켓이 연결하려는 주소를 연결 직전에 한 번 더 본다.
- 리디렉션마다 같은 검사를 다시 하고, 5번까지만 따른다.
- 프록시 환경변수를 쓰지 않고, 쿠키가 없고, 연결을 재사용하지 않는다.
- 상한: 요청 한 번 30초, 공고 3MB, 첨부 20MB, 그림 3.5MB, 공모전 한 건에 요청 30번(거부된 요청도 센다).
- 소유자의 다른 서비스는 공개 이름이어도 가져오지 않는다(`CONTEST_DENY_HOSTS`. 대시보드 주소의 호스트는 자동으로 들어간다).
- 테스트(`internal/safefetch`): `TestPublicAddressClassification`, `TestLiteralNonPublicAddressesAreRefused`, `TestLocalhostByNameIsRefused`, `TestNameResolvingToANonPublicAddressIsRefused`, `TestRedirectToANonPublicAddressIsRefused`, `TestRedirectLoopIsStopped`, `TestConnectionGoesToTheAddressThatWasChecked`, `TestResponseSizeIsCapped`, `TestSlowResponseIsAbandoned`, `TestFetchesPerJobAreCapped`, `TestEnvironmentProxyIsIgnored`, `TestPublicSiteIsFetched`. 이름 풀이는 테스트 안에서 띄운 실제 DNS 서버로 한다.

### 읽는 것

- 공고 HTML(문자 인코딩은 헤더와 문서 선언으로 판별. EUC-KR 페이지 포함), 공고의 그림(6장까지. 8KB보다 작은 것은 아이콘으로 보고 버린다), 첨부 문서(PDF·HWP·HWPX, 5개까지. 링크 주소나 링크 글자에 `.pdf`·`.hwp`가 있는 것). 파일 종류는 이름이 아니라 내용으로 정한다.
- HWP 5(복합 파일 안의 `BodyText` 레코드)와 HWPX(zip 안의 XML)는 이 저장소의 파서가 텍스트만 꺼낸다. 외부 프로그램을 부르지 않으며, PDF와 같이 한도가 걸린 자식 프로세스에서 돈다.
- 읽지 못한 것(스캔한 PDF, 암호·배포용 HWP, 너무 큰 문서, 막힌 주소, 잘린 본문)은 brief 끝의 "러너가 읽지 못한 것"에 적는다. 이 문장은 모델이 아니라 러너가 쓴다.

### 백엔드

- **주 백엔드는 Claude Code CLI**(`claude`)다. 수정하지 않은 실행 파일을 러너 전용 OS 사용자로 돌리고, 그 사용자로 소유자가 직접 로그인한다(소유자의 구독). 러너는 CLI가 보관하는 로그인 정보를 읽지도, 복사하지도, API 호출에 쓰지도 않는다.
- CLI는 **모델로만** 쓴다. 모델 호출 한 번마다 `claude --print`를 새로 띄우고, 내장 도구를 모두 끈다: `--tools ""`, `--disallowedTools "mcp__*"`, `--strict-mcp-config`, `--safe-mode`, `--disable-slash-commands`, `--permission-mode dontAsk`, `--permission-prompts none`, `--no-session-persistence`. CLI가 시작하면서 스스로 보고하는 도구 목록을 읽어, 답을 싣는 도구(`StructuredOutput`) 말고 하나라도 있으면 그 호출을 바로 죽이고 결과를 버린다.
- 도구 호출은 구조화된 출력(`--json-schema`)으로 대신한다. 모델은 `{action, input}` 하나를 답할 뿐이고, 그 동작(`fetch_page`, `submit_result`)은 러너의 에이전트 루프가 화이트리스트와 스키마 검사를 거쳐 한다. 그래서 두 백엔드가 같은 작업 종류 선언(`contest.BriefKind`)을 쓴다.
- CLI 프로세스가 받는 것: 빈 작업 디렉터리, 환경변수 `PATH`·`HOME`(있으면 `CLAUDE_CONFIG_DIR`·`LANG`·`TZ`)과 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`(자동 업데이트·통계·오류 보고 끔). 대시보드 토큰과 대체 백엔드의 키는 넘기지 않는다. 러너는 시작할 때 자기 프로세스를 같은 사용자의 다른 프로세스가 읽지 못하게 하고(`PR_SET_DUMPABLE=0`: `/proc/<pid>/environ`과 메모리), 비밀값 파일은 root 소유라 러너 사용자가 열 수 없다.
- **대체 백엔드는 환경 파일에서 고르는 하니스 코어의 제공자**(소유자의 키)다: `CONTEST_FALLBACK_PROVIDER`(기본 `deploy`), `CONTEST_FALLBACK_API_KEY`, `CONTEST_FALLBACK_MODEL`(기본은 그 제공자의 기본 모델, `deploy`는 `deepseek-ai/deepseek-v4.1-flash-1017`). 상태와 brief의 `backend`는 그 제공자 이름(`deploy`), `model`은 고른 모델 ID다. CLI가 사용량 한도에 걸리거나(`limit-reached`), 로그인되어 있지 않거나 만료됐거나(`not-signed-in`), 그 밖에 실패하면(`error`) 그 공모전부터 대체 백엔드로 쓴다. 공모전마다 CLI를 먼저 시도하므로 한도가 풀리거나 다시 로그인하면 저절로 돌아온다. 키가 없으면 대체 백엔드는 없고, CLI를 쓸 수 없는 동안 상태는 `error`다. 예전 변수 `CONTEST_DEEPSEEK_API_KEY`·`CONTEST_DEEPSEEK_MODEL`이 남아 있으면 러너는 시작하지 않고 새 변수 이름을 알려 준다.
- 대체 백엔드의 모델이 그림을 읽으면(`deploy`의 두 모델) 공고의 그림을 CLI와 똑같이 보낸다. 읽지 못하면 그림을 보내지 않고, 모델에게 보이지 않는 그림이 몇 장 있다고 알리며, brief에 "공고의 그림 N개는 반영되지 않았습니다"를 러너가 적는다.

### 상태 보고

- 보내는 것: 지금 백엔드와 모델, `idle`·`running`(처리 중인 공모전 id)·`error`, 대체 백엔드를 쓰는지와 이유, CLI 로그인 여부와 만료 시각(`claude auth status`가 알려 줄 때), 마지막 오류, 마지막 실행의 결과.
- 오류 문장은 러너가 고른 고정된 한국어 문장이다. CLI나 제공자가 출력한 글은 사용량 한도가 풀리는 시각 말고는 전달하지 않는다.
- 보내지 않는 것: 토큰, 키, 계정 이메일·조직·구독 종류. 뒤의 셋은 읽지도 않는다.
- 언제: 공모전 처리 시작과 끝, 백엔드가 바뀐 순간, 한 공모전을 오래 처리하는 동안 5분마다, 쉬는 동안에는 타이머 주기(5분)마다.
- 같은 요청이 3번 실패하면 그 요청은 더 시도하지 않는다(대시보드에서 다시 요청하면 처음부터). 백엔드 탓인 실패(로그인, 한도, 키 거부)는 공모전의 실패로 세지 않는다.
- 실행 사이의 기억은 상태 파일 하나(`state/state.json`: 마지막 실행, 주 백엔드가 내려간 이유, 요청별 실패 횟수)이고 비밀값은 들어가지 않는다. 잠금 파일이 두 실행이 겹치는 것을 막는다.

### 개발 빌드

`-tags dev`로 빌드한 러너에는 스위치 두 개가 더 있다: `CONTEST_DEV_FAKE_BACKEND=1`(CLI 대신 가짜 모델), `CONTEST_DEV_LOOPBACK=127.0.0.1:<포트>`(fetcher가 그 loopback 주소 하나만 읽게 함. 로컬 페이지 서버용). 운영 빌드에는 이 코드가 없다: 스위치와 `safefetch.AllowLoopbackForDev`는 `//go:build dev` 파일에만 있고, CI가 태그 없는 실행 파일에 `CONTEST_DEV_` 문자열이 없는지 확인하며, `scripts/deploy.ps1`도 같은 검사를 한다.

## 자식 프로세스와 테스트 한도

### 2026-11-25에 있었던 일

`go test -race -tags dev ./internal/contest/` 한 번이 `contest.test` 프로세스를 394개(16.6GB)까지 만들어 ser8의 메모리 27GB와 스왑을 채웠고, OOM killer가 사용자 systemd 관리자와 대시보드의 Cloudflare 터널, vaultwarden을 죽였다.

원인: 문서 파서는 같은 실행 파일을 다시 띄운 자식에서 돈다. 그 자식이 파서 노릇을 하려면 실행 파일이 `main`(테스트는 `TestMain`) 맨 앞에서 함수 하나를 불러야 했는데, `internal/contest`의 테스트에는 그 호출이 없었다. 파서로 띄운 `contest.test`는 모르는 인자를 무시하고 **테스트 전체를 다시 돌렸고**, 그 테스트들이 첨부 문서마다 또 파서를 띄웠다. 깊이에 끝이 없었다. 시간 제한은 직계 자식만 죽였고 그 아래는 남았다.

### 지금 막는 것

코드:

1. 파서인지 아닌지는 `internal/extract`가 초기화될 때 환경변수 표식(`HARNESS_EXTRACT_WORKER`)으로 정한다. 파서를 띄울 수 있는 실행 파일은 모두 이 패키지를 링크하므로, `main`·플래그·테스트보다 먼저 빠짐없이 적용된다. 불러야 하는 함수가 없으니 빠뜨릴 수 없다(`TestProcessStartedAsAWorkerNeverRunsTheTests`, `internal/contest`의 `TestThisTestBinaryParsesAttachmentsAsAWorker`).
2. 표식을 가진 프로세스는 파서를 띄우지 못한다(`TestProcessWithTheWorkerMarkStartsNoWorker`). 1이 언젠가 깨져도 자식은 한 단계에서 끝난다.
3. 자식 프로세스는 `internal/child` 한 곳에서만 띄운다: 시간 제한이 필수이고, 시간이 되거나 호출이 취소되면 프로세스 그룹 전체를 SIGKILL하며, 끝난 프로그램이 남긴 프로세스도 죽이고, 부모가 먼저 죽으면 자식도 죽는다(Linux `PDEATHSIG`). 입력은 정해진 바이트나 일반 파일뿐이고 출력에는 상한이 있다(`TestHangingProgramIsKilledAtTheDeadlineWithWhatItStarted`, `TestWhatAProgramLeavesBehindIsKilled`, `TestOutputPastTheLimitEndsTheProgram`, `internal/llm/claudecli`의 `TestHangingProgramIsKilledWithWhatItStarted`).

실행 환경:

- **테스트는 `scripts/test.sh`로만 돌린다.** 컴파일을 먼저 따로 하고(저장소의 코드는 실행되지 않는다), 테스트 실행은 한도 안에 가둔다. systemd 사용자 관리자가 있으면 scope(cgroup)의 `MemoryMax=3G`·`TasksMax=150`, 없으면 rlimit(프로세스당 주소 공간 3G, 이 사용자의 태스크 수를 시작 시점 + 150으로 제한)이고, 어느 쪽이든 전체 600초와 패키지당 `-timeout 2m`이다. 끝난 뒤 테스트 바이너리로 도는 프로세스가 남아 있으면 죽이고 실패로 보고한다. 한도는 환경변수(`HARNESS_TEST_MEMORY`, `HARNESS_TEST_TASKS`, `HARNESS_TEST_SECONDS`)로 바꾼다.
- CI도 같은 스크립트를 쓴다.
- 운영 유닛에는 `MemoryMax`·`TasksMax`가 있고, 러너 유닛은 실행이 끝나면 cgroup에 남은 것을 모두 정리한다.

rlimit 방식의 한계: 메모리 한도가 실행 전체가 아니라 프로세스 하나의 주소 공간이고, `-race`는 주소 공간 한도와 같이 쓸 수 없어 그때는 태스크 수와 시간 한도만 남는다.

## 기술 스택

대시보드와 같게 맞췄다: Go(`net/http`, 표준 라이브러리 우선), SQLite(`modernc.org/sqlite`, cgo 없음), Vite + React + TypeScript, Biome, Vitest, GitHub Actions, systemd + `scripts/deploy.ps1`.

대시보드와 다른 점:

| 다른 점 | 이유 |
|---|---|
| 패키지를 `internal/` 아래에 관심사별로 나눔 (대시보드는 `cmd/server` 한 패키지) | 두 실행 파일이 코어를 같이 쓰고, 사용자 격리·키 암호화 같은 경계를 패키지 경계로 강제하려고 |
| CSRF 검사가 `Host` 헤더가 아니라 설정한 공개 주소와 비교하고, 세션별 토큰 헤더를 추가로 요구 | 여러 사용자의 자료가 있는 서비스라 한 겹 더 둠. `Origin`도 fetch 메타데이터도 없는 쓰기 요청은 받지 않는다 |
| 허용 목록이 새 계정뿐 아니라 로그인 전체와 기존 세션에 적용됨 | "모두에게 열기 전" 단계에서 목록에서 빼면 바로 막혀야 한다 |
| tailnet 주소가 아니라 `127.0.0.1`에서 대기 | 터널이 같은 호스트에서 붙으면 충분하고, tailnet에 노출할 이유가 없다 |
| 오류 응답이 `{code, message}` JSON (대시보드는 평문) | 화면이 사유별 안내문을 고르려면 고정된 코드가 필요하다 |
| systemd 유닛을 저장소에 두고 격리 옵션을 걸음 | 남의 파일을 읽는 서비스라 프로세스가 볼 수 있는 파일과 주소를 유닛에서 줄였다 |
| CI가 `main` 푸시와 PR에서만 돌고 테스트에 `-race` | 같은 검사가 두 번 도는 것을 피함. 큐와 루프가 고루틴을 쓴다 |
| 테스트를 `go test`가 아니라 `scripts/test.sh`로 실행(CI 포함) | 테스트가 프로세스를 띄운다. 잘못됐을 때 기계가 아니라 테스트가 죽게 한다('자식 프로세스와 테스트 한도') |
| 의존성 추가: `github.com/ledongthuc/pdf`, `golang.org/x/net`, `react-markdown`, `remark-gfm` | PDF 텍스트 추출, HTML 읽기와 문자 인코딩 판별, Markdown 표시. 직접 만들 일이 아니다 |
| contest-runner의 주 백엔드가 API가 아니라 Claude Code CLI | 소유자의 결정(구독 사용). CLI는 도구를 모두 끄고 모델로만 쓴다 |
| contest-runner의 비밀값 파일이 root 소유 `/etc/harness/contest-runner.env` (대시보드와 study는 서비스 사용자의 `server.env`) | 러너는 자기 사용자로 Claude CLI를 띄운다. 그 프로세스가 파일을 열 수 없어야 한다 |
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

테스트는 실제 LLM 키도, Google 클라이언트도, 로그인된 Claude CLI도 없이 돈다. 제공자 구현과 Google 로그인은 로컬 테스트 서버에, 루프와 큐는 대본 제공자에, Claude CLI는 대역 스크립트에 붙여 검사한다. 이 기기에 `claude`가 설치돼 있으면 테스트 둘(`TestRealProgram*`)이 실제 실행 파일을 **로그인 정보가 없는 빈 설정 디렉터리로** 띄워 도구가 꺼지는지 본다(설치돼 있지 않으면 건너뛴다. 누구의 계정도 쓰지 않는다).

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
| PDF·HWP 파서 | `ledongthuc/pdf`와 자체 HWP·HWPX 파서, 자식 프로세스에서 메모리 768MB·CPU 30초·전체 45초 | `internal/extract` |
| 스캔 PDF | 거부(OCR 없음) | `internal/extract` |
| 텍스트 인코딩 | 올린 텍스트 파일은 UTF-8만. 웹 페이지는 선언된 인코딩을 따른다 | `internal/extract` |
| contest-runner 백엔드 | 주: Claude Code CLI(모델 `sonnet`), 대체: 환경 파일의 `CONTEST_FALLBACK_*`(기본 Deploy, `deepseek-ai/deepseek-v4.1-flash-1017`) | `cmd/contest-runner/main.go` |
| contest-runner 실행 한도 | 한 번에 공모전 3건, 건당 20분, 모델 호출 10번·150만 토큰, CLI 호출 한 번 10분, 같은 요청 3번 실패하면 중단 | `internal/contest/runner.go`, `brief.go`, `internal/llm/claudecli` |
| contest-runner 가져오기 한도 | 건당 요청 30번, 요청 30초, 공고 3MB·6만 자, 첨부 5개·20MB·4만 자, 그림 6장·3.5MB | `internal/contest/reading.go` |
| contest-runner 주기 | 지난 실행이 끝나고 5분 뒤, 실행 중 상태 재보고 5분마다 | `deploy/contest-runner.timer`, `internal/contest/runner.go` |
| 대시보드에 닿는 주소 | 공개 주소 권장(유닛이 tailnet 대역을 커널에서 막는다). tailnet 주소를 쓰려면 유닛에 한 줄 추가 | `deploy/contest-runner.service` |
| brief 언어와 독자 | 한국어, "참가를 고민하는 한국 대학생" | `internal/contest/brief.go` |
| 테스트 한도 | 메모리 3G, 태스크 150, 전체 600초, 패키지당 2분 | `scripts/test.sh` |

## 알려진 한계

- PDF 2.0 머리(`%PDF-2.`)인 파일은 파서가 받지 않아 "읽을 수 없음"으로 거부된다.
- PDF에서 낱말 사이 간격과 줄바꿈은 어림으로 복원한다. 다단 편집이나 표는 읽는 순서가 섞일 수 있다.
- 큰 글꼴 매핑을 가진 PDF는 추출이 느릴 수 있다(라이브러리가 글자마다 표를 훑는다). 시간 안에 못 끝나면 "읽을 수 없음"이다.
- HWP는 5.x 형식의 본문 글자만 읽는다. 암호가 걸린 문서, 배포용 문서, 3.x 이전 형식은 읽지 못하고 brief에 그렇게 적힌다. 표와 글상자 안의 글은 파일에 놓인 순서대로 나온다.
- 공고 본문을 자바스크립트로 그리는 사이트는 러너에게 빈 페이지로 보인다(브라우저를 쓰지 않는다). 첨부는 링크 주소나 링크 글자에 `.pdf`·`.hwp`가 있어야 첨부로 본다.
- Claude CLI는 호출마다 새로 뜨므로 그때까지의 대화를 매번 통째로 다시 보낸다. 공모전 한 건에 모델 호출이 여러 번이면 그만큼 구독 사용량을 쓴다.

## 실제로 확인하지 못한 것

- **실제 LLM 호출**: 어떤 제공자에도 실제 요청을 보낸 적이 없다(키 없음). DeepSeek·Deploy·Anthropic·OpenAI·OpenRouter 요청·응답 형식은 2026-11-25의 공식 문서를 따랐고 테스트 서버로만 확인했다. DeepSeek의 오류 응답 본문 형식은 문서에 없어 HTTP 상태만으로 분류한다. Deploy에 대해 확인하지 못한 것: 실제 주소와 키 인증, 도구 호출과 `reasoning_content`를 돌려보내는 여러 차례 대화, GLM의 `reasoning` 필드를 돌려보내지 않아도 되는지, base64 그림을 실제로 읽는지와 크기 한도(문서: base64 미디어 20MB). 실제 모델이 `list_materials` → `read_materials` → `submit_result` 순서를 지시문대로 따르는지, 노트와 brief의 품질이 어떤지는 모른다.
- **로그인된 Claude Code CLI**: 러너 사용자로 로그인할 수 없었고, 이 기기의 다른 계정 로그인은 테스트에 쓰지 않았다. 확인한 것은 설치된 실제 CLI(2.1.329)를 로그인 없이 띄웠을 때 러너의 플래그에서 CLI가 보고하는 도구가 `StructuredOutput` 하나뿐이고 MCP 서버가 없으며 작업 디렉터리에 아무것도 쓰지 않는다는 것, 그리고 로그인 없는 실패가 `not-signed-in`으로 분류된다는 것이다. 확인하지 못한 것: 로그인된 CLI가 `{action, input}` 모양으로 답하는지, 그림을 읽는지, 사용량 한도에 걸렸을 때의 문구가 분류 규칙과 맞는지(맞지 않아도 HTTP 429는 한도로, 그 밖은 `error`로 분류되어 대체 백엔드로 넘어간다), 프롬프트가 명령 실행·파일 읽기를 시켜도 정말 못 하는지. 마지막 것은 소유자가 러너 사용자로 로그인한 뒤 `HARNESS_CLAUDE_LIVE=1 scripts/test.sh -run TestLiveProgramCannotAct ./internal/llm/claudecli/`로 확인할 수 있다.
- **실제 대시보드와 실제 공모전 사이트**: 러너를 실제 대시보드에 붙여 본 적이 없다. 계약 문서의 검사를 그대로 하는 로컬 대역과 로컬 페이지 서버로만 돌렸다.
- **Google 로그인**: 실제 Google로 해 본 적이 없다(OAuth 클라이언트 없음). 흐름은 Google을 흉내 낸 테스트 서버로 확인했다.
- **배포된 환경**: systemd 유닛과 타이머는 `systemd-analyze verify`로 문법만 확인했고 ser8에서 띄워 본 적이 없다. 특히 Claude CLI가 러너 유닛의 격리 옵션 아래에서 도는지는 모른다(`docs/deploy.md`의 첫 실행 확인). `scripts/deploy.ps1`은 실행해 보지 못했다(이 기기에 PowerShell이 없다).
- **테스트 한도에 실제로 걸리는 경우**: `scripts/test.sh`의 scope(cgroup) 방식은 CI의 runner에서만 돌았고(이 기기에는 systemd 사용자 관리자가 떠 있지 않아 rlimit 방식으로 돌렸다), 그 한도에 걸려 죽는 상황은 일부러 만들어 보지 않았다. rlimit 방식의 태스크 한도는 이 기기에서 `sleep` 400개를 띄워 보아 한도 근처(133개)에서 막히는 것을 확인했다.
- **브라우저**: 화면은 Chromium에서만 끝까지 눌러 봤다(데스크톱 폭과 390px 폭).
