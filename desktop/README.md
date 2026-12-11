# Mentora 윈도우 앱

study 서비스를 내 PC에서 혼자 쓰는 데스크톱 앱이다. 서버(study.eno74.party)와 계정 로그인이 없다.

- 데이터(과목, 자료, 노트, 작업)는 PC에 둔다: `%APPDATA%\Mentora`의 SQLite와 원본 파일.
- LLM API 키는 Windows 자격 증명 관리자에 둔다. 요약은 앱이 제공자 API를 바로 호출한다.
- Google 드라이브 동기화는 선택이다. 앱 안의 유일한 로그인이다.

구조: Tauri 2 창(`desktop/src-tauri`)이 Go 백엔드(`cmd/mentora`, 사이드카 `mentora-core.exe`)를 띄운다. 백엔드는 study 서비스 코드(`internal/study`, `internal/queue`, `internal/llm` …)와 화면(`web/`)을 그대로 쓰고, `127.0.0.1`의 임의 포트에서 창 하나에만 응답한다. 데스크톱 전용 코드는 `internal/desktop`에 있다.

## 설치

1. 설치 파일은 **main에서 만든 것만** 받는다. GitHub의 [Releases](https://github.com/Eno74/mentora/releases)에 main이 빌드할 때마다 초안(draft) 릴리스 `desktop-build-<번호>`가 생긴다(초안은 저장소 권한이 있는 사람만 본다). 또는 [Desktop 워크플로](https://github.com/Eno74/mentora/actions/workflows/desktop.yml?query=branch%3Amain)에서 **branch가 main인** 성공한 실행의 Artifacts `mentora-windows`를 받는다. PR 실행은 빌드·테스트만 하고 설치 파일을 올리지 않는다.
   - 받은 파일은 같이 있는 `SHA256SUMS.txt`와 맞춰 본다. PowerShell: `Get-FileHash .\Mentora_*_x64-setup.exe` 의 값이 목록의 값과 같아야 한다.
2. `Mentora_<버전>_x64-setup.exe`를 실행한다. 현재 사용자에게만 설치하므로 관리자 권한이 필요 없다. (`Mentora_<버전>_x64_en-US.msi`는 PC 전체에 설치하는 MSI다. 둘 중 하나만 쓴다.)
3. 설치 파일에 코드 서명이 없어서 처음 실행할 때 **"Windows의 PC 보호"(SmartScreen)** 창이 뜬다. **추가 정보 → 실행**을 누른다.
4. 시작 메뉴의 **Mentora**를 실행한다. WebView2 런타임은 Windows 10/11에 들어 있다. 없으면 설치 프로그램이 받아 설치한다.

처음 할 일: **설정 → LLM API 키**에 키를 저장하고, **과목**에서 과목을 만들고 자료를 올린 뒤 요약을 실행한다.

| 무엇 | 어디 |
|---|---|
| 데이터베이스, 올린 원본 | `%APPDATA%\Mentora\mentora.db`, `%APPDATA%\Mentora\materials\` |
| 로그 | `%APPDATA%\Mentora\logs\mentora.log` |
| API 키, 드라이브 토큰 | 자격 증명 관리자 → Windows 자격 증명 → `Mentora:…` |
| 창 크기·위치, WebView2 프로필 | `%APPDATA%\party.eno74.mentora`, `%LOCALAPPDATA%\party.eno74.mentora` |

앱을 지워도 `%APPDATA%\Mentora`와 자격 증명은 남는다. 완전히 지우려면 둘 다 직접 지운다.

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

## 나중에 Microsoft Store(MSIX)로 낼 때

이번 범위가 아니다. 그때 할 일:

1. Partner Center 개발자 계정을 만들고 앱 이름 `Mentora`를 예약한다. 패키지 ID(Identity Name, Publisher)를 받는다.
2. Tauri는 MSIX를 직접 만들지 않는다. 빌드한 `Mentora.exe`, `mentora-core.exe`, `web/` 리소스를 MSIX로 묶는다(`makeappx` 또는 MSIX Packaging Tool, 매니페스트는 `runFullTrust` 데스크톱 앱). 아이콘은 `src-tauri/icons`의 `Square*Logo.png`, `StoreLogo.png`를 쓴다.
3. 스토어 제출본은 Microsoft가 서명하므로 SmartScreen 경고가 없어진다. 스토어 밖 배포를 계속하면 코드 서명 인증서를 사서 `bundle.windows`의 서명 설정을 채운다.
4. MSIX 앱의 `%APPDATA%` 쓰기는 패키지별 위치로 가상화된다. 기존 설치에서 옮길 사용자는 드라이브 동기화로 옮기면 된다.
5. 스토어 정책: 개인정보처리방침 URL(드라이브, LLM 제공자로 보내는 데이터 설명), 연령 등급, 스크린샷.
6. Google OAuth 동의 화면에 앱 홈페이지·개인정보처리방침을 등록하고 게시 상태를 프로덕션으로 둔다.
