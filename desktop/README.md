# Mentora 윈도우 앱

study 서비스를 내 PC에서 혼자 쓰는 데스크톱 앱이다. 서버(study.eno74.party)와 계정 로그인이 없다.

- 데이터(과목, 자료, 노트, 작업)는 PC에 둔다: `%APPDATA%\Mentora`의 SQLite와 원본 파일.
- LLM API 키는 Windows 자격 증명 관리자에 둔다. 요약은 앱이 제공자 API를 바로 호출한다.
- API 키 대신 이 PC에 설치하고 내 구독으로 로그인한 AI CLI(Claude Code, Codex CLI, Antigravity CLI)로 실행할 수도 있다. 아래 [로컬 AI CLI](#로컬-ai-cli).
- Google 드라이브 동기화는 선택이다.
- 학교 LMS 연결도 선택이다. 아래 [학교 LMS](#학교-lms).

구조: Tauri 2 창(`desktop/src-tauri`)이 Go 백엔드(`cmd/mentora`, 사이드카 `mentora-core.exe`)를 띄운다. 백엔드는 study 서비스 코드(`internal/study`, `internal/queue`, `internal/llm` …)와 화면(`web/`)을 그대로 쓰고, `127.0.0.1`의 임의 포트에서 창 하나에만 응답한다. 데스크톱 전용 코드는 `internal/desktop`에 있다.

## 설치

1. 설치 파일은 **main에서 만든 것만** 받는다. GitHub의 [Releases](https://github.com/Eno74/mentora/releases)에 main이 빌드할 때마다 초안(draft) 릴리스 `desktop-build-<번호>`가 생긴다(초안은 저장소 권한이 있는 사람만 본다). 또는 [Desktop 워크플로](https://github.com/Eno74/mentora/actions/workflows/desktop.yml?query=branch%3Amain)에서 **branch가 main인** 성공한 실행의 Artifacts `mentora-windows`를 받는다. PR 실행은 빌드·테스트만 하고 설치 파일을 올리지 않는다.
   - 받은 파일은 같이 있는 `SHA256SUMS.txt`와 맞춰 본다. PowerShell: `Get-FileHash .\Mentora_*_x64-setup.exe` 의 값이 목록의 값과 같아야 한다.
2. `Mentora_<버전>_x64-setup.exe`를 실행한다. 현재 사용자에게만 설치하므로 관리자 권한이 필요 없다. (`Mentora_<버전>_x64_en-US.msi`는 PC 전체에 설치하는 MSI다. 둘 중 하나만 쓴다.)
3. 설치 파일에 코드 서명이 없어서 처음 실행할 때 **"Windows의 PC 보호"(SmartScreen)** 창이 뜬다. **추가 정보 → 실행**을 누른다.
4. 시작 메뉴의 **Mentora**를 실행한다. WebView2 런타임은 Windows 10/11에 들어 있다. 없으면 설치 프로그램이 받아 설치한다.

처음 할 일: **설정 → LLM API 키**에 키를 저장하거나 **설정 → 로컬 AI CLI**에서 CLI를 켜고, **과목**에서 과목을 만들고 자료를 올린 뒤 요약을 실행한다.

| 무엇 | 어디 |
|---|---|
| 데이터베이스, 올린 원본 | `%APPDATA%\Mentora\mentora.db`, `%APPDATA%\Mentora\materials\` |
| 로그 | `%APPDATA%\Mentora\logs\mentora.log` |
| 로컬 AI CLI의 작업 폴더 (실행마다 만들고 지움) | `%APPDATA%\Mentora\cli-work\` |
| API 키, 드라이브 토큰, 학교 LMS 세션을 봉인하는 키 | 자격 증명 관리자 → Windows 자격 증명 → `Mentora:…` |
| 창 크기·위치, WebView2 프로필 | `%APPDATA%\party.eno74.mentora`, `%LOCALAPPDATA%\party.eno74.mentora` |

앱을 지워도 `%APPDATA%\Mentora`와 자격 증명은 남는다. 완전히 지우려면 둘 다 직접 지운다.

## 로컬 AI CLI

API 키 대신, 내 PC에 설치한 공식 AI CLI를 내 구독으로 로그인해 두고 Mentora가 그 CLI를 불러 노트 만들기, 요약, 강의계획서 읽기, 녹취 분류를 하게 할 수 있다. 데스크톱 앱에서만 된다(웹 서비스는 API 키만).

| CLI | 설치 (공식 문서) | 로그인 (CLI 자기 명령) |
|---|---|---|
| Claude Code | [code.claude.com/docs](https://code.claude.com/docs/en/setup) | `claude auth login` |
| Codex CLI | [developers.openai.com/codex](https://developers.openai.com/codex/cli) | `codex login` (ChatGPT로 로그인) |
| Antigravity CLI (`agy`) | [antigravity.google/docs](https://antigravity.google/docs/getting-started/) | `agy`를 실행하면 첫 화면에서 로그인 |

사용자가 할 일:

1. 쓸 CLI를 공식 설치 방법으로 설치한다. 앱은 `PATH`와 각 설치 프로그램의 기본 위치(`%USERPROFILE%\.local\bin`, `%APPDATA%\npm`, `%LOCALAPPDATA%\agy\bin`)에서 찾는다. 설치 직후 못 찾으면 Mentora를 다시 시작한다.
2. **설정 → 로컬 AI CLI**에서 **로그인 창 열기**를 누르면 CLI의 로그인 명령이 새 터미널 창에서 열린다. 거기서 브라우저로 내 계정에 로그인하고 창을 닫는다. 터미널에서 위 명령을 직접 실행해도 된다.
3. **다시 확인**을 눌러 "로그인됨"이 보이면 **Mentora에서 쓰기**를 누른다. 모델은 비워 두면 CLI에 설정한 기본 모델을 쓴다. 그 뒤 노트·요약·강의계획서·녹취 화면의 제공자 목록에 이 CLI가 나온다.

실행 방식: 작업(예: PDF 몇 쪽의 노트, 자료 요약, 강의계획서 읽기, 녹취 문단 20개 분류)마다 CLI를 헤드리스로 한 번 실행한다. 지시, 자료 글, 결과 JSON 형식을 표준 입력으로 넘기고, 그림은 그 실행만의 임시 폴더(`cli-work\run-…`)에 두고, CLI가 낸 최종 답 하나를 결과로 받는다. 답이 형식에 맞지 않으면 이유를 붙여 한 번 더 맡기고, 그래도 안 되면 실패로 남긴다. 실패한 노트는 기존처럼 **이어서 만들기**로 이어받는다. 취소하거나 시간(실행당 20분)이 지나면 CLI와 그 CLI가 띄운 프로세스를 모두 끝낸다(Windows 작업 개체).

CLI에 주는 권한은 각 CLI의 설정으로 좁힌다.

| CLI | 실행 옵션 |
|---|---|
| Claude Code | `-p` · `--tools Read` · `--permission-mode dontAsk`(작업 폴더 안 읽기만) · `--strict-mcp-config` · `--disallowedTools mcp__*` · `--setting-sources project`(사용자 설정의 훅·허용 규칙 안 읽음) · `--no-session-persistence` |
| Codex CLI | `exec` · `features.shell_tool=false`(명령 실행 끔) · `features.view_image=false` · `web_search=disabled` · `--ignore-user-config`(사용자 MCP 서버 안 띄움) · `--sandbox read-only` · `--ephemeral`, 그림은 `--image`로 첨부 |
| Antigravity CLI | `--input-format stream-json`(프롬프트를 표준 입력으로) · `--mode accept-edits`(명령·웹·MCP·작업 폴더 밖 파일은 승인이 필요하고, 헤드리스에서는 거절됨) · `--sandbox` |

오류는 알아듣는 문구로 보여 준다: CLI를 못 찾음, 로그인 안 됨·만료(로그인 창을 다시 열라고), 플랜 사용량 한도(한도가 풀린 뒤 다시), 그 밖의 오류. CLI가 출력한 원문은 화면에 보이지 않고 로그(`logs\mentora.log`)에 끝부분만 남는다.

### 약관 경계 (2026-12-11에 세 약관을 다시 읽고 정함)

- **Claude Code** ([Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)): 사용자가 수정하지 않은 공식 Claude Code에 자기 구독으로 로그인해 실행하는 것은 허용된다. 앱이 claude.ai 로그인을 직접 띄우거나, OAuth 토큰·세션을 읽고 복사하고 저장하거나 중계하는 것, 바이너리를 바꾸는 것, 사용량을 대신 결제하거나 되파는 것은 안 된다. Mentora는 `claude auth status`/`claude auth login`(CLI 자기 명령)만 쓰고 자격 증명 파일을 열지 않는다. Claude·Anthropic 이름과 로고는 기능 이름이나 로고로 쓰지 않고, "Claude Code (이 PC)"처럼 무엇을 실행하는지 평문으로만 적는다.
- **Antigravity** ([Additional Terms 6절](https://antigravity.google/terms), 2026-11-30 개정): 수정하지 않은 하네스를 헤드리스 CLI로 실행하거나 ACP로 연결하거나 다른 하네스의 도구·서브에이전트로 부르는 것은 허용된다. Antigravity OAuth 토큰을 다른 소프트웨어에서 쓰는 것, 런타임 우회, 하네스를 바깥 에이전트 루프의 원시 모델 프록시로 쓰는 것, 계정 공유는 안 된다. Mentora는 작업 하나를 통째로 맡기고 답 하나를 받는다. 모델 턴이나 토큰 단위로 주고받지 않는다.
- **Codex CLI**: ChatGPT로 로그인한 `codex exec`를 같은 방식으로 실행한다. 로그인은 `codex login`(OpenAI 자기 흐름)이고, Mentora는 `codex login status`로 상태만 묻는다.
- 사용량은 사용자 본인의 플랜에서 나가고, 각 CLI 회사와 사용자 사이의 약관을 따른다. Mentora는 사용량을 대신 결제하거나 다른 사람과 나누지 않는다.

## 학교 LMS

**설정 → 학교 LMS**에 학교 이름과 LMS 주소(예: 서울과기대 `https://eclass.seoultech.ac.kr/ilos/main/main_form.acl`)를 넣고 **연결하고 로그인**을 누르면 앱이 창을 하나 더 열어 학교의 로그인 화면을 그대로 보여 준다. 거기서 학교 계정으로 로그인한다(인증 코드·승인 단계도 그 창에서). 앱은 비밀번호를 받지 않는다. 창이 페이지를 열 때마다 그 LMS 주소의 쿠키를 백엔드에 넘기고, 백엔드는 그 쿠키로 LMS가 열리면 세션을 저장하고 창을 닫는다. 로그인 창은 비공개 프로필이라 창을 닫으면 아무것도 남지 않는다. 세션이 만료되면 화면에 **다시 로그인**이 뜬다.

- 세션(쿠키, 또는 Canvas 액세스 토큰)은 AES-256-GCM으로 봉인해 `mentora.db`에 두고, 봉인 키는 자격 증명 관리자에 둔다. 드라이브 사본에는 들어가지 않는다. 로그에는 오류 코드만 남고 쿠키·주소·페이지 내용은 남지 않는다.
- 읽기 전용: 모든 요청은 학교 LMS 호스트로만 가고, 주소에 로그아웃·삭제·제출·저장·쓰기·수강신청·취소·업로드·출석 같은 동작이 있으면 보내기 전에 막는다. 온라인 강의 보기 화면은 학습 시간이 기록되므로 열지 않는다. 요청 사이는 1초 이상 띄우고, 한 번 동기화에 내려받는 파일은 100개까지다.
- 어댑터: **ILOS·ASTRA**(자이닉스 e-Class, `/ilos/cls/st/…` 강의실 화면) — 수강 과목, 강의자료실 글의 첨부, 공지, 할 일 목록의 과제·시험 마감. ILOS는 목록을 POST로만 주므로 그 목록 주소 다섯 개에만 POST를 보낸다. **Canvas** — REST API(`/api/v1`)로 과목, 파일(파일 탭이 숨겨진 과목은 모듈에서), 과제·퀴즈 마감, 공지. 로그인 창 대신 Canvas의 액세스 토큰을 넣어도 된다.
- 어댑터가 없는 LMS(무들 등)나 어댑터가 읽지 못하게 된 LMS는 **AI로 읽는 방법 배우기**를 누른다. 고른 AI(API 키나 로컬 AI CLI)가 라운드마다 앱이 읽어 준 페이지 요약을 보고 다음에 읽을 주소를 고르거나 "레시피"(과목 목록·자료가 있는 주소와 뽑는 규칙, JSON)를 낸다. 페이지는 앱의 읽기 전용 클라이언트가 GET으로만 읽으므로 AI가 다른 사이트나 동작 주소를 골라도 보내지 않는다. 레시피는 받기 전에 실제로 돌려 보고, 안 맞으면 이유를 AI에게 돌려준다. 받은 레시피는 저장되고, 그 뒤 동기화는 AI 없이 레시피대로 한다. 실패하면 읽은 페이지까지 저장해 두고 다음 시도가 이어받는다. 둘러본 페이지 내용은 고른 AI 제공자에게 보내진다.
- 과목 고르기: 연결하면 과목과 과목별 파일 수를 불러온다. 동기화할 과목을 체크하고, 넣을 Mentora 과목을 고른다(기본은 같은 학수번호나 이름의 과목, 없으면 새 과목).
- 가져오기: PDF·텍스트 파일은 과목 자료로 들어간다(노트 만들기는 사용자가 누른다). PPT·HWP·열람 전용·20MB 넘는 파일은 LMS 링크로만 남긴다. 마감·시험은 **플래너에 추가**를 눌러야 들어가고, 이미 넣은 마감의 날짜가 바뀌면 과목 화면에 날짜 변경 제안으로 뜬다. 강의 자막(vtt·srt)은 같은 주차 PDF가 하나면 그 PDF의 녹취로 붙고, 아니면 PDF를 고르라고 묻는다. 가져온 것은 LMS의 ID와 파일 SHA-256으로 기억해서 다시 가져오지 않는다.
- 동기화: 앱을 켜고 20초 뒤(마지막 동기화가 30분보다 오래됐으면)와 설정한 간격(기본 6시간)마다 새 것만 가져온다. **지금 동기화**로 바로 할 수도 있다.
- **연결 해제**는 세션·레시피·봉인 키와 기다리던 마감·공지·자막을 지운다. 가져온 자료와 가져온 기록은 남는다(다시 연결해도 같은 파일을 또 가져오지 않는다).

앱과 백엔드 사이: 백엔드가 표준 출력에 `MENTORA_LMS_LOGIN <주소>`를 쓰면 앱이 로그인 창을 열고, 페이지마다 표준 입력으로 `LMS_COOKIES <JSON의 hex>`를, 사용자가 창을 닫으면 `LMS_LOGIN_CLOSED`를 보낸다. 백엔드는 로그인이 확인되면 `MENTORA_LMS_CLOSE`를 쓴다.

## Google 드라이브 동기화

**설정 → Google 드라이브 → Google 드라이브 연결**을 누르면 기본 브라우저에서 Google 로그인이 열린다(앱 창 안의 Google 로그인은 Google이 막는다). 계정을 고르고 드라이브 접근을 허용하면 브라우저가 앱이 잠깐 연 `http://127.0.0.1:<포트>/`로 돌아오고, 연결이 끝난다. 그 뒤 **지금 동기화**를 누를 때마다 동기화한다.

- 권한은 `drive.file` 하나다. 앱은 자기가 만든 파일만 보고, 드라이브의 다른 파일은 읽지 못한다.
- 로그인은 PKCE와 루프백 리디렉트를 쓴다. 리프레시 토큰은 자격 증명 관리자에만, 액세스 토큰은 메모리에만 있다.
- **연결 끊기**는 Google에 토큰 폐기를 요청하고 PC에서 토큰을 지운다. 드라이브에 올린 파일은 남는다.

드라이브에는 `Mentora` 폴더가 생긴다.

```
Mentora/
  mentora-data.db   동기화되는 데이터: 과목, 자료(추출한 텍스트 포함), 끝난 작업과 노트
  materials/        올린 원본 파일
  notes/            끝난 작업의 노트를 Markdown으로 (드라이브에서 읽기용)
  conflicts/        충돌 때 진 쪽의 데이터 사본
```

API 키, 세션, 진행 중인 작업은 올리지 않는다. 동기화는 진행 중인 요약 작업이 없을 때만 한다.

어느 쪽이 바뀌었는지는 마지막 동기화와 비교해 정한다. 한쪽만 바뀌었으면 그쪽을 다른 쪽에 맞춘다. 양쪽이 다 바뀌었으면 **나중에 바뀐 쪽이 이기고**(last-writer-wins) 진 쪽은 `conflicts/`에 `mentora-data conflict <시각> <PC 이름>.db`로 남는다. 지워진 자료의 원본은 드라이브 휴지통으로 간다(30일 보관).

### 오너가 한 번 할 일: OAuth 클라이언트 만들기

드라이브 연결에는 "데스크톱 앱" 유형의 OAuth 클라이언트가 필요하다. 서버 로그인에 쓰는 기존 Google Cloud 프로젝트에 하나 더 만든다. 서버의 웹 클라이언트는 건드리지 않는다.

1. [Google Cloud 콘솔](https://console.cloud.google.com/)에서 기존 프로젝트를 고른다.
2. **API 및 서비스 → 라이브러리**에서 **Google Drive API**를 사용 설정한다.
3. **Google 인증 플랫폼 → 데이터 액세스**(예전 이름: OAuth 동의 화면 → 범위)에 `.../auth/drive.file`을 추가한다. 민감하지 않은 범위라 Google 검토가 필요 없다.
4. **대상**(게시 상태)이 **테스트**이면 리프레시 토큰이 7일 뒤 만료되어 매주 다시 연결해야 한다. **프로덕션으로 게시**하면 이 제한이 없다. 테스트로 둘 때는 쓸 Google 계정을 테스트 사용자에 넣는다.
5. **클라이언트 → 클라이언트 만들기 → 애플리케이션 유형: 데스크톱 앱**, 이름 `Mentora desktop`으로 만든다.
6. 나온 클라이언트 ID와 클라이언트 보안 비밀을 GitHub 저장소 **Settings → Secrets and variables → Actions**에 저장한다.
   - `MENTORA_GOOGLE_CLIENT_ID`
   - `MENTORA_GOOGLE_CLIENT_SECRET`
7. Desktop 워크플로를 main에서 다시 실행(**Run workflow**, branch: main)해 새 설치 파일을 받는다.

데스크톱 클라이언트의 보안 비밀은 Google도 비밀로 취급하지 않는다(설치 파일 안에 들어 있다). 그래도 저장소에는 넣지 않고 빌드할 때만 넣는다. 두 값이 없으면 앱은 그대로 동작하고, 드라이브 항목만 "설정되어 있지 않습니다"라고 나온다.

## 개발

필요한 것: Go(`go.mod`의 버전), Node 22.12 이상, Rust stable, Windows에서는 WebView2와 Visual Studio C++ 빌드 도구. (Tauri 문서의 [Prerequisites](https://v2.tauri.app/start/prerequisites/))

```sh
npm --prefix web ci
npm --prefix desktop ci
npm --prefix desktop run dev      # 개발 창
npm --prefix desktop run build    # 설치 파일: desktop/src-tauri/target/release/bundle/
```

`dev`와 `build`는 먼저 `desktop/scripts/prepare.mjs`를 실행한다. 이 스크립트가 화면(`web/dist`)을 빌드하고 백엔드를 `desktop/src-tauri/binaries/mentora-core-<target>.exe`로 빌드한다. 드라이브를 시험하려면 그 전에 `MENTORA_GOOGLE_CLIENT_ID`, `MENTORA_GOOGLE_CLIENT_SECRET` 환경 변수를 둔다.

창 없이 백엔드만 돌릴 수도 있다(Linux 서버 포함). `-tags dev` 빌드는 키를 메모리에만 두어 자격 증명 저장소가 없는 곳에서도 돈다. 배포하지 않는다.

```sh
npm --prefix web run build
go build -tags dev -o /tmp/mentora ./cmd/mentora
token=$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')
(echo "$token"; cat) | /tmp/mentora -web web/dist -data /tmp/mentora-data
# 출력된 MENTORA_READY <주소>에 대해 브라우저로 <주소>/api/desktop/open?token=<token> 을 연다.
# 표준 입력을 닫으면(Ctrl+D) 백엔드가 멈춘다.
```

테스트: `scripts/test.sh ./internal/desktop/... ./internal/study/...`. 드라이브는 `internal/desktop/gdrive/gdrivetest`의 가짜 Google 서버로 시험한다. CI의 Desktop 워크플로는 Windows에서 같은 테스트와 실제 자격 증명 관리자 테스트를 돌린 뒤 설치 파일을 만든다. main 푸시와 수동 실행만 설치 파일을 아티팩트와 초안 릴리스로 올린다. 워크플로가 쓰는 외부 액션은 커밋 SHA로 고정했다.

아이콘은 `desktop/app-icon.svg`에서 만든다. 바꾼 뒤 `npm --prefix desktop run tauri -- icon app-icon.svg -o src-tauri/icons`를 실행하고 `icons/android`, `icons/ios`, `icon.icns`는 지운다.

## 보안 메모

- 백엔드는 `127.0.0.1`에서만 듣고, `Host`가 자기 주소가 아닌 요청(DNS rebinding)을 거절한다.
- 창의 세션은 실행할 때마다 만드는 1회용 실행 토큰으로만 생긴다. 앱이 토큰을 백엔드의 표준 입력으로 넘기고, 창이 그 토큰으로 한 번 연다. 그 밖의 API 규칙(세션 쿠키, CSRF 토큰, 같은 출처 검사)은 웹 서비스와 같다.
- 창은 자기 페이지와 백엔드 페이지만 연다. 다른 주소(노트 안의 링크, 드라이브 로그인)는 기본 브라우저로 넘긴다. 앱 페이지에는 Tauri API 권한을 주지 않는다.
- 로컬 AI CLI는 사용자 환경 변수(`MENTORA_*` 제외)로 실행한다. 백엔드는 CLI의 자격 증명 파일이나 키체인 항목을 읽지 않는다. CLI 코드(`internal/desktop/localcli`)는 가짜 CLI 스크립트로 시험한다(감지, 실행, 재시도, 취소·시간 초과 때 프로세스 트리 종료, 오류 분류).

## 나중에 Microsoft Store(MSIX)로 낼 때

이번 범위가 아니다. 그때 할 일:

1. Partner Center 개발자 계정을 만들고 앱 이름 `Mentora`를 예약한다. 패키지 ID(Identity Name, Publisher)를 받는다.
2. Tauri는 MSIX를 직접 만들지 않는다. 빌드한 `Mentora.exe`, `mentora-core.exe`, `web/` 리소스를 MSIX로 묶는다(`makeappx` 또는 MSIX Packaging Tool, 매니페스트는 `runFullTrust` 데스크톱 앱). 아이콘은 `src-tauri/icons`의 `Square*Logo.png`, `StoreLogo.png`를 쓴다.
3. 스토어 제출본은 Microsoft가 서명하므로 SmartScreen 경고가 없어진다. 스토어 밖 배포를 계속하면 코드 서명 인증서를 사서 `bundle.windows`의 서명 설정을 채운다.
4. MSIX 앱의 `%APPDATA%` 쓰기는 패키지별 위치로 가상화된다. 기존 설치에서 옮길 사용자는 드라이브 동기화로 옮기면 된다.
5. 스토어 정책: 개인정보처리방침 URL(드라이브, LLM 제공자로 보내는 데이터 설명), 연령 등급, 스크린샷.
6. Google OAuth 동의 화면에 앱 홈페이지·개인정보처리방침을 등록하고 게시 상태를 프로덕션으로 둔다.
