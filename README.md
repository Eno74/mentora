# Mentora

강의 자료를 올리면 각자 가져온 LLM API 키로 학습 노트를 만들어 주는 공부 서비스. 웹(study.eno74.party)과 윈도우 앱이 같은 코드와 화면을 쓴다.

## 지금 되는 것

| 기능 | 웹 | 윈도우 앱 |
|---|---|---|
| 로그인 | Google 로그인, 허용 목록에 있는 계정만 | 없음(혼자 쓰는 앱) |
| LLM API 키 저장 | 서버 DB에 암호화해 저장 | Windows 자격 증명 관리자 |
| 과목 만들기, 자료 올리기(PDF, UTF-8 텍스트·Markdown) | ○ | ○ |
| 요약 작업 → 노트(Markdown) 읽기 | ○ | ○ |
| 강의 노트(PDF 쪽마다) + 원문 PDF ↔ 노트 전환, 과목별 노트 규칙 | ○ | ○ |
| 수업 녹취(txt·srt·vtt) → 쪽마다 "교수님 말씀", 과목별 모아 보기 | ○ | ○ |
| 강의 옆 AI 대화: 드래그한 글·잘라낸 영역으로 질문, 스트리밍 답, 근거 쪽 버튼, 갈래와 세션 나무 | ○ | ○ |
| 작업 상태(대기·실행·완료·실패)와 실패 사유 | ○ | ○ |
| 강의계획서·시간표 캡처 읽기 → 확인 후 저장, 바뀐 날짜는 변경 제안 | ○ | ○ |
| 에브리타임 시간표 링크로 과목 가져오기 → 확인 후 저장 | ○ | ○ |
| 과목 홈(개요·성적 비율·주차 표·시험 범위) | ○ | ○ |
| 플래너: 내 시간·목표, 오늘 할 일, 다시 짜기, 주·월 캘린더, .ics 내보내기 | ○ | ○ |
| 위젯용 최근 노트 API(`docs/widget-api.md`) | ○ | |
| Google 드라이브 동기화(`drive.file`) | | 선택 |

- 제공자: DeepSeek, Deploy, Anthropic, OpenAI, OpenRouter. 사용자가 제공자와 모델 ID를 고르고 자기 키를 쓴다. 자동 재시도는 없고, 실패한 작업은 사유를 보여 주고 사용자가 다시 실행한다.
- 자료가 모델 컨텍스트보다 길면 자르지 않고 나눠 요약한 뒤 합친다.
- 스캔한 PDF(텍스트 없음)는 올릴 때 거부한다. OCR은 없다.

## 구성

```mermaid
flowchart LR
  subgraph server ["웹"]
    B[브라우저] -->|study.eno74.party, Cloudflare Tunnel| S[cmd/study<br>Go 서버, 컨테이너]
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

- **서버** `cmd/study`: 여러 사용자용. SQLite 하나에 사용자별로 격리해 저장하고, 작업 큐를 한 프로세스에서 돌린다. ser8의 `apps` 계정 rootless Podman 컨테이너로 돈다.
- **화면** `web/`: Vite + React + TypeScript. 서버와 앱이 같은 빌드(`web/dist`)를 내준다.
- **윈도우 앱** `desktop/` + `cmd/mentora`: Tauri 2 창이 Go 백엔드를 사이드카로 띄운다. 백엔드는 서버와 같은 `internal/study` 코드를 한 사람용으로 루프백에서 돌린다. 데이터는 `%APPDATA%\Mentora`. 설치·드라이브·보안은 [desktop/README.md](desktop/README.md).

새 기능은 `internal/`과 `web/`에 넣어 웹과 앱 둘 다에서 돌게 한다. 앱에만 있는 것은 `internal/desktop`, 서버에만 있는 것(로그인, 세션)은 `internal/study/web`에 둔다.

### 지키는 원칙

- 모델이 읽는 것(올린 자료)과 모델의 출력은 신뢰하지 않는 데이터다. 실행하지 않고 HTML로 그대로 그리지 않는다. 노트는 React 요소로 그리고 그림은 불러오지 않는다.
- 작업 종류(`agent.Kind`, `internal/study/kinds.go`)마다 쓸 수 있는 도구가 정해져 있고, 도구는 그 작업에 배정된 자료만 본다.
- 사용자 소유 데이터의 SQL은 모두 `internal/tenant`를 거쳐 사용자 ID에 묶인다. 남의 ID는 없는 ID와 똑같이 404다(`internal/study/web/isolation_test.go`).
- API 키는 저장한 뒤 화면으로 돌아가지 않고(끝 4자리만), 로그·오류 문장에 나오지 않는다. 제공자의 오류 응답 본문도 남기지 않는다.
- PDF 파싱은 같은 실행 파일을 자식 프로세스로 다시 띄워 메모리·시간 상한 안에서 한다. 자식 프로세스는 `internal/child`에서만 띄운다.
- 테스트 로그인과 가짜 제공자는 `-tags dev` 빌드에만 들어간다. CI가 운영 실행 파일에 없는지 확인한다.
- 올린 원본을 내주는 경로는 강의 화면의 PDF 뷰어용 `GET /api/materials/{id}/file` 하나다. 그 자료의 주인에게만, `application/octet-stream`·`Content-Disposition: attachment`·`CSP sandbox`로 보낸다. 브라우저가 문서로 열지 않고 화면의 pdf.js가 바이트로 받아 그린다.

### 강의 노트와 원문 전환

PDF 하나를 쪽마다 빠짐없이 옮긴 정리 노트(작업 종류 `lecture_note`, `internal/study/lecture.go`). 오너의 강의 노트 규칙을 따른다: 모든 쪽, 그림 속 글자도 본문으로, 가려진 빈칸 복원, 볼드는 원본 볼드만, 진짜 빈칸 추정은 `==하이라이트==`, 수식은 `$…$`.

- 강의 화면에서 버튼을 눌러야 시작한다. 만들 때마다 새 판이고 이전 판은 남는다. 진행(쓴 쪽 수)·취소·이어서 만들기가 있다.
- PDF를 격리된 자식 프로세스에서 다시 읽는다(`extract.ReadLecture`). 볼드 글꼴 글자는 `**…**`, 나중에 그려진 주석(흰 잉크, 채운 도형, 텍스트 상자, 도장)이나 채운 사각형·그림 밑에 깔린 글자는 `[[covered: …]]`로 표시해 모델에 준다. 쪽을 렌더하지 않고 내용 스트림의 글자를 읽으므로 주석을 지울 필요가 없다. 쪽의 그림(JPEG 그대로, 8비트 표본은 PNG)은 그림 입력을 받는 모델(`providers.Info.Images`)에만 같이 보낸다. 받지 못하는 모델이면 그 쪽 블록에 그림 속 글자를 옮기지 못했다고 적게 한다.
- 몇 쪽씩(최대 10쪽·추정 1만 2천 토큰·그림 20장) 부르고 부분마다 바로 저장한다. 실패·취소된 판은 아직 안 쓴 첫 쪽부터 잇는다. 모델은 블록(`from`~`to` 쪽 + Markdown)으로 답하고, 서버가 모든 쪽이 블록이나 `skipped`(이유 필수)에 있는지 검사해 빠진 쪽을 돌려보낸다. 원본에서 볼드가 아닌 `**…**`는 저장 전에 벗긴다.
- 블록마다 원문 쪽(`lecture_note_blocks.page_from/page_to`)이 있어 쪽→블록, 블록→쪽을 둘 다 찾는다. 과목 화면의 "강의 노트 규칙"(4천 자)이 지시문에 붙고, 판마다 시작할 때의 규칙을 같이 저장한다.
- 강의 화면(`#/materials/{id}`): 원문 PDF(pdf.js)와 노트를 탭으로, 영역 폭 960px 이상이면 나란히 본다. 전환해도 같은 자리다(PDF 5쪽 → 노트 5쪽 블록, 노트에서 읽던 문단은 PDF가 같은 쪽이면 그 문단으로 복원). 나란히 볼 때는 만지는 쪽이 앞서고 다른 쪽이 따라간다. 노트의 "원문 N쪽"은 그 쪽 PDF로 간다. 단축키는 Tab(입력란 밖, Shift+Tab은 포커스 이동 그대로). 위치 규칙과 테스트는 `web/src/lib/lecture.ts`. `#/materials/{id}/{쪽}`은 그 쪽 PDF를 펼친 채로 연다.

### 수업 녹취와 교수님 말씀

이미 받아쓴 수업 녹취(txt, srt, vtt; 2MB)를 PDF 강의자료와 짝지어 올린다(과목 화면 또는 강의 화면). 음성 파일 받아쓰기는 없다. 녹취는 올린 사용자만 보고, 올린 파일 자체는 저장하지 않는다(`internal/study/transcript`, `internal/study/transcripts.go`).

- 형식은 내용으로 정한다: `WEBVTT` 머리면 vtt, 큐 시각 줄이 있으면 srt, 아니면 시각 없는 txt. 큐 안의 태그(`<v 화자>` 포함), NOTE·STYLE 블록, 자동 자막의 앞 큐 반복은 뺀다.
- **이름 걸러내기(저장 전)**: 성씨로 시작하는 한글 이름 모양 낱말 뒤에 "네·예·여기요" 같은 대답이 3번 이상 이어지는 구간(출석 부르기)과, 대답 없이 이름이 4개 이상 이어지는 구간을 통째로 빼고, 거기서 찾은 이름과 "OOO 학생/씨"로 불린 이름은 다른 곳에서도 `○○○`로 가린다. 화면에는 뺀 구간 수와 이름 개수만 보여 주고 이름은 어디에도 남기지 않는다. 반 명단 없이 모양으로만 찾으므로 이름 아닌 낱말을 가리거나, 대답 없이 하나씩 불린 이름을 놓칠 수 있다.
- 문단: 4초 넘게 쉰 곳(40자 이상일 때), 300자를 넘긴 뒤 문장 끝, 600자에서 끊는다. txt는 빈 줄도 문단 경계다.
- **쪽 짝짓기**: 문단과 쪽을 글자 두 개씩(한글)·낱말(영문) tf-idf로 비교하고, 쪽은 앞으로 가며 가끔 되돌아간다는 순서 비용으로 전체 경로를 고른다. 글이 분명히 맞는 문단은 "자료 설명", 같은 쪽 문단 사이에서 어느 쪽 글과도 안 맞는 문단은 "자료에 없는 말", 시험·출제·외워 같은 말이 있으면 "시험 언급"으로 바로 정한다. 나머지(쪽이나 분류가 애매한 것)만 "추정"으로 저장해 두고, 사용자가 "AI로 정리"를 눌러야 모델(작업 종류 `transcript_map`, 사용자 키)이 후보 쪽 안에서 쪽과 분류를 정한다. 20문단씩 부르고 부분마다 저장하므로 실패·취소 뒤에는 남은 문단만 이어서 한다. 후보 밖 쪽이나 빠진 문단은 모델에 돌려보낸다.
- 강의 화면 아래 "교수님 말씀 · N쪽"에 보고 있는 PDF 쪽의 말(분류·시각), 노트 블록마다 접힌 "교수님 말씀"이 붙는다. 과목의 "교수님 말씀 모아 보기"(`#/courses/{id}/remarks`)는 시험 언급과 자료에 없는 말만 모으고 각 쪽으로 링크한다.
- 과목 화면의 "자료 밖 내용 출제 여부" 메모(1천 자)는 과목마다 따로 두고 모아 보기에 같이 보인다. 시험 언급은 자료·쪽·시각과 함께 남겨 두어 플래너가 우선순위에 쓸 수 있다(`store.Remarks(…, "exam")`); 플래너는 아직 쓰지 않는다.

### AI 대화와 세션 나무

강의 화면 오른쪽 440px 패널(접기·펼치기). 강의에 남는 폭이 960px 미만이면 화면 아래에서 올라오는 시트로 연다. 서버는 `internal/study/chat.go`, 저장은 `internal/study/store/chat.go`(`006_chat.sql`), 화면은 `web/src/lib/ChatPanel.tsx`.

- 질문하기: 원문 PDF(pdf.js 글자 층), 노트, 수업 녹취의 "교수님 말씀"에서 글을 드래그하면 "질문하기" 버튼이 뜨고, 누르면 그 글과 쪽 번호가 입력란에 첨부로 붙는다. 원문의 "영역 선택"으로 끌면 그 부분을 그림으로 잘라 붙인다. 드래그할 수 있는 곳은 `data-ask-source`(`pdf`·`note`·`transcript`)와 `data-ask-page`로 표시한 요소다.
- 그림 첨부는 그림을 읽는 모델(`providers.Info.Images`, 키 목록의 `images`)일 때만 보내고, 아니면 보내기를 막고 이유를 보여 준다. 그림을 못 읽는 모델로 이어 가는 대화에는 앞선 그림이 "볼 수 없는 그림" 문장으로 들어간다.
- 답: 사용자가 보내기를 눌러야 저장된 키로 부른다. 제공자 스트리밍(`llm.Streamer`: Anthropic Messages, OpenAI 호환 Chat Completions)으로 JSON 줄(`application/x-ndjson`)을 바로 흘려 보낸다. 중지하면 그때까지 쓴 글을 "중지한 답"으로 저장하고, 실패한 답은 "다시 답하기"로 같은 질문에 다시 답한다. 윈도우 앱에서 켠 로컬 AI CLI를 고르면 답 하나를 작업 하나로 맡기고(`chat_answer`, 대화와 질문을 과제로, 질문의 그림만 첨부), CLI가 쓰는 도중의 글은 중계하지 않고 다 쓴 답을 한 번에 보여 준다. 질문마다 자료 쪽(지금 쪽·세션 쪽·첨부 쪽과 그 주변, 2만 4천 토큰 안, 짧은 자료는 전부)을 함께 주고, 답의 `[p.N]` 중 실제로 준 쪽만 "근거 · 원문 N쪽" 버튼이 된다.
- 갈래: 답변마다 "여기서 갈래"는 그 답변까지의 대화를 맥락으로 이어받은 새 세션이다. 맥락은 복사하지 않고 `branch_message_id`(갈래가 시작된 답변)를 따라 매번 다시 읽는다. `parent_id`는 나무에서 위 세션이다.
- 세션 나무: 패널 오른쪽 위 "세션 나무"에서 그 쪽의 세션을 위→아래 노드와 선으로 보고(지금 세션은 채운 원), 노드 메뉴로 열기·이름 바꾸기·가지 접기·지우기를 한다.
- 지우기(오너 결정): 지운 세션의 갈래는 남아서 지운 세션의 위 세션에(뿌리였으면 맨 위로) 붙는다. 갈래의 맥락은 그대로다. 지운 세션은 목록에서 빠지고, 갈래가 읽는 데까지의 메시지만 숨겨 보관하다가 읽는 갈래가 없어지면 함께 지워진다.
- 세션은 과목·강의·쪽에 묶인다. 강의를 읽기만 하는 동안 패널은 쪽을 따라가며 그 쪽에서 마지막으로 대화한 세션을 바로 연다(오너 결정). 질문하거나 세션을 고르거나 근거 쪽으로 가면 그 대화에 머문다. 윈도우 앱의 드라이브 동기화에 대화도 실린다.

## 과목 정보와 플래너

과목 홈은 오너 볼트의 "<과목> MOC" 노트를 따른다: 개요·교재·성적 비율·수업 시간, 다음 시험과 범위, 주차 표(주·날짜·주제·핵심 질문·연결된 자료와 그 노트), 시험·과제 일정.

- **강의계획서 읽기**: 과목 홈에서 강의계획서(PDF·텍스트)나 시간표 캡처(PNG·JPEG·WebP, 5MB)를 올리고 '올리고 읽기 시작'을 눌러야 모델이 돈다(작업 종류 `syllabus`, 사용자 키). 올린 파일은 `course_imports`에만 두고(과목당 최근 5개), 텍스트는 추정 6만 토큰까지. 그림은 제공자에 그림으로 보낸다(`llm.Image`); 그림을 못 읽는 모델이면 작업이 실패로 끝난다. 시간표에 여러 과목이 있으면 그 과목 이름과 맞는 수업 시간만 쓴다. 실패한 작업은 같은 파일로 '다시 시도'한다.
- **에타 시간표 링크**: 과목 목록의 '에타 시간표 링크로 가져오기'(`#/timetable`)에 공유 링크(`https://everytime.kr/@…`, `/app/@…`)를 붙이면 서버가 에브리타임에 그 시간표를 묻는다(`internal/everytime`, LLM·키 없음). 링크의 식별자(영숫자·`-`·`_`, 64자까지)만 `api.everytime.kr`로 보내고, 10초 타임아웃, 응답 1MB 상한, 리디렉션 안 따름, 계정당 10분에 20번. 학기와 과목(이름·학수번호·교수·요일·시간·강의실)을 확인 화면에 채우고, 학수번호가 같은 과목이 있으면 그 과목 갱신(수업 시간·교수·학수번호만 바뀜)을 기본으로 제안한다. 과목마다 새 과목·기존 과목 갱신·가져오지 않기를 고르고 저장해야 들어간다. 시간표 주인 정보와 링크는 저장·로그에 남기지 않는다. 비공식 엔드포인트라 바뀔 수 있다: 친구 공개·없는 시간표·응답 이상이면 이유를 말하고 시간표 캡처 올리기를 안내한다(로그에는 상태 코드만). 개발 빌드는 네트워크 없이 표본 시간표로 답한다(`@private`, `@missing`, `@broken`은 각 오류).
- **자동 저장 없음**: 읽은 결과는 작업 결과에만 있다. 확인 화면(`#/courses/{id}/import/{job}`)에서 고친 뒤 '과목에 저장'해야 과목에 들어간다.
- **바뀐 날짜는 제안**: 저장할 때 같은 종류·같은 이름(공백·문장부호·대소문자 무시)의 일정이나 같은 주가 이미 다른 날짜를 갖고 있으면 덮어쓰지 않고 변경 제안을 남긴다. 과목 홈에서 기존 일정과 제안을 나란히 보고 '변경 승인'하면 날짜가 바뀌고, '기존 일정 유지'면 그대로다. 비어 있던 날짜는 바로 채운다. '과목 정보 고치기'(편집기)는 사람이 직접 쓴 값이라 그대로 저장한다.
- **내 시간**: 공부하는 하루(기본 09:00–23:00), 하루 최대 공부 시간(기본 240분), 요일마다 반복되는 막힌 시간(수면·알바·기타, 자정을 넘을 수 있음), 과목별 목표(A+ / 패스). 과목의 수업 시간도 막힌 시간이고, 그 사이 공강이 공부 시간이 된다.
- **계획 짜기**(`internal/study/planner`, 날짜 계산만, LLM 없음): 시험·퀴즈 범위의 주차(주제가 있는 주)를 단원 하나씩, 없으면 범위 글을, 그것도 없으면 복습 3개로 나눈다. 단원 하나는 A+ 90분·목표 없음 60분·패스 45분이고, 시험 전 21일·14일·7일에 고르게 편다. 과제는 예상 시간(기본 120분)을 60분 조각으로 마감 전 7일에 편다. 마감이 몰려 창 안에 다 안 들어가면 뒤에서부터 채워 본 '가장 늦은 날'을 따라 앞당겨 넣고, 그래도 안 되면 '시간이 없어 못 넣은 것'으로 보여 준다. 하루 최대와 막힌 시간은 넘지 않는다.
- **밀림과 다시 짜기**: 체크한 단원은 그대로 두고, 나머지(지난 날 체크 안 한 것 포함)를 오늘부터 남은 날에 다시 나눈다. 다시 짠 계획은 기존 계획과 나란히 보여 주고 '새 계획 적용'을 눌러야 저장한다. 계획이 이미 있으면 날짜 변경 승인, 과목 정보 저장, 시간·목표 저장 때 자동으로 다시 짠다.
- **캘린더**: 주·월 보기(시험·과제·수업·계획), `GET /api/planner/calendar.ics` 내보내기(시간대 없는 지역 시각).
- 윈도우 앱 드라이브 동기화는 과목 정보·계획·막힌 시간·설정을 같이 옮기고, 읽기 전 올린 파일(`course_imports`)은 PC에 남긴다.

## 로컬 개발

필요한 것: Go(`go.mod`의 버전), Node 22.12 이상. 앱까지 빌드하려면 Rust stable과 Tauri 준비물([desktop/README.md](desktop/README.md#개발)).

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

- **Go 테스트는 `go test`가 아니라 `scripts/test.sh`로만 돌린다**(CI도 같다). 테스트가 자식 프로세스를 띄우므로, 잘못되면 기계가 아니라 테스트가 죽도록 메모리 3G·태스크 150·전체 600초·패키지당 2분 한도 안에 가두고, 끝난 뒤 남은 프로세스를 죽이고 실패로 알린다. ser8은 운영 서비스와 같이 쓰는 기계다. 한도 없이 돌린 테스트 하나가 메모리를 다 써 다른 서비스가 죽은 적이 있다.
- systemd 사용자 관리자가 없으면 rlimit 방식으로 떨어진다. 그때 `-race`는 메모리 한도와 같이 쓸 수 없어 빼고 돌린다. 스크립트는 Linux용이다(Windows에서는 WSL).
- 제공자 구현과 Google 로그인은 로컬 테스트 서버로, 에이전트 루프와 큐는 가짜 제공자로, 드라이브는 `internal/desktop/gdrive/gdrivetest`의 가짜 Google 서버로 시험한다. 실제 제공자에 요청을 보내는 테스트는 없다.
- CI: `.github/workflows/ci.yml`(위 검사 전체, 컨테이너 이미지와 Quadlet 유닛), `.github/workflows/desktop.yml`(Windows에서 앱 테스트·빌드).

## 배포

### 웹 (study.eno74.party)

ser8에서 eno74로, 저장소 루트에서:

```sh
deploy/podman/deploy.sh study --dry-run    # 할 일만 보여 준다
deploy/podman/deploy.sh study              # 빌드 → apps 계정으로 옮김 → 재시작 → 상태 확인
deploy/podman/deploy.sh study --rollback   # 직전 이미지로 되돌림
```

커밋하지 않은 변경이 있으면 멈춘다. 서버 쪽 파일(`/home/apps/study/`의 `server.env`, `master.key`, `data/`)은 스크립트가 읽거나 복사하지 않는다. 방식은 [docs/containers.md](docs/containers.md), 처음 준비(Google OAuth 클라이언트, 마스터 키, 터널)와 운영 메모는 [docs/deploy.md](docs/deploy.md).

옛 system 유닛(`deploy/study.service`, `scripts/deploy.ps1`)은 컨테이너로 옮기기 전 방식이다. 되돌리기([docs/study-container-cutover.md](docs/study-container-cutover.md))에만 남겨 두었다.

### 윈도우 앱

`main`에 앱에 닿는 변경(`desktop/`, `web/`, `cmd/mentora/`, `internal/` …)이 들어가면 GitHub Actions의 Desktop 워크플로가 설치 파일을 빌드해 초안 릴리스 `desktop-build-<번호>`와 아티팩트 `mentora-windows`로 올린다(수동 실행도 된다). PR은 빌드·테스트만 한다. 오너가 설치 파일을 써 본 뒤 초안을 게시한다. 코드 서명은 아직 없다. 자세한 것은 [desktop/README.md](desktop/README.md).

## 설정 변수

값은 저장소에 두지 않는다.

| 이름 | 어디 | 메모 |
|---|---|---|
| `STUDY_PUBLIC_URL` | 서버 `server.env` | 브라우저가 접속하는 주소. 교차 출처 검사와 Google 리디렉션 주소의 기준 |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | 서버 `server.env` | Google 로그인용 웹 애플리케이션 OAuth 클라이언트 |
| `STUDY_ALLOWED_EMAILS` | 서버 `server.env` | 로그인 허용 계정(쉼표 구분). `*`는 모두, 비우면 아무도 |
| `STUDY_MASTER_KEY` 또는 `STUDY_MASTER_KEY_FILE` | 서버 | 사용자 API 키를 암호화하는 키. 둘 중 하나. 컨테이너는 `_FILE`을 쓴다 |
| `STUDY_ADDR`, `STUDY_DATA_DIR`, `STUDY_WEB_DIR` | 서버 | 대기 주소, 데이터 디렉터리, 화면 경로. 컨테이너에서는 유닛이 정한다 |
| `MENTORA_GOOGLE_CLIENT_ID`, `MENTORA_GOOGLE_CLIENT_SECRET` | 앱 빌드 환경, GitHub Actions 비밀값 | 드라이브 동기화용 데스크톱 앱 OAuth 클라이언트. 없으면 드라이브만 꺼진다 |
| `STUDY_API_PROXY` | `web/` 개발 서버(`npm run dev`) | `/api`를 넘길 서버 주소. 기본 `http://localhost:8091` |
| `HARNESS_TEST_MEMORY`, `HARNESS_TEST_TASKS`, `HARNESS_TEST_SECONDS` | `scripts/test.sh` | 테스트 한도 바꾸기 |

서버 변수의 설명은 [deploy/study.env.example](deploy/study.env.example)에 있다. Go 모듈 경로(`harness/...`)와 `HARNESS_` 접두사는 레포 이름을 바꾸기 전 것이 그대로 남아 있다.

## 폴더 구조

| 경로 | 맡은 일 |
|---|---|
| `cmd/study` | 웹 서버 실행 파일. 설정 읽기와 조립만 한다 |
| `cmd/mentora` | 윈도우 앱의 백엔드(사이드카) |
| `internal/llm` | 제공자와 무관한 모델 호출 한 번의 모양, 오류 분류, 토큰 수 추정. 아래 `anthropic`, `openai`(OpenAI 호환 고정 목록), `providers`(제공자 목록·기본 모델·컨텍스트 크기), `fake`(개발·테스트용), `llmtest` |
| `internal/agent` | 에이전트 루프, 작업 종류 선언, 결과 스키마 검사, 나눠 처리한 결과 합치기 |
| `internal/queue` | SQLite 작업 큐. 동시 실행 한도, 재시작 복구 |
| `internal/tenant` | 사용자 소유 테이블의 SQL을 사용자 ID에 묶는 곳 |
| `internal/sqlitedb`, `internal/secretbox` | SQLite 열기, AES-256-GCM 암호화 |
| `internal/extract`, `internal/child` | 업로드 파일 텍스트 추출, 자식 프로세스 실행(시간·출력 상한, 프로세스 그룹 종료) |
| `internal/everytime` | 에브리타임 공유 시간표 링크 읽기(링크 검사, 요청, XML 해석) |
| `internal/study` | 학습 기능: 키, 과목·자료, 작업 종류, 자료 나누기, 작업 실행, 과목 정보(강의계획서 읽기·변경 제안·에타 시간표), 플래너, .ics. `store`는 스키마와 저장소(스키마 변경은 `store/migrations/NNN_*.sql`에 새 번호로 더한다), `planner`는 계획의 날짜 계산 |
| `internal/study/web` | HTTP: Google 로그인, 세션, CSRF, JSON API, 위젯, 화면 파일. 앱 백엔드용 데스크톱 모드 |
| `internal/desktop` | 앱 전용: 자격 증명 관리자, Google 드라이브 연결과 동기화(`gdrive`) |
| `web/` | 화면 |
| `desktop/` | Tauri 2 앱 껍데기, 설치 파일 빌드 |
| `deploy/podman/` | 컨테이너 이미지, Quadlet 유닛, 배포 스크립트, apps 계정 egress 규칙 |
| `deploy/`, `scripts/deploy.ps1` | 서버 환경변수 예시, 옛 system 유닛과 배포 스크립트(되돌리기용) |
| `scripts/test.sh` | 한도 안에서 테스트 돌리기 |
| `docs/` | `containers.md`(컨테이너 방식), `deploy.md`(처음 준비와 운영 메모), `study-container-cutover.md`(컨테이너로 옮긴 절차와 되돌리기), `widget-api.md`(위젯 API 계약) |

## 알려진 한계

- PDF 2.0 머리(`%PDF-2.`) 파일은 읽지 못한다. 다단 편집이나 표는 읽는 순서가 섞일 수 있다.
- 데이터베이스 자동 백업이 없다(`docs/deploy.md` 운영 메모).
- 앱 설치 파일에 코드 서명이 없어 처음 실행할 때 SmartScreen 경고가 뜬다.
- 수업 녹취의 이름 걸러내기와 쪽 짝짓기 기준값은 지어낸 녹취로만 맞춰 봤다. 실제 녹취(자동 받아쓰기 오류, 영어 슬라이드에 한국어 강의)에서는 "추정"으로 남는 문단이 많을 수 있다.
- AI 대화의 스트리밍은 제공자 형식을 테스트 서버로만 확인했다. Deploy는 스트림 끝의 토큰 수(`stream_options`)를 문서에 적지 않아 보내지 않으므로 그 답의 토큰 수는 0으로 남는다.
- 강의 노트는 실제 모델로 만들어 보지 않았다. 그림 입력 요청 형식은 테스트 서버로만 확인했고, 가려진 글자·볼드 찾기는 테스트용 PDF로만 확인했다. 실제 강의 PDF(PowerPoint 내보내기, 필기 앱 주석)에서 얼마나 맞는지는 아직 모른다.

## 앞으로 할 것

목표는 자료를 넣으면 플래너가 날마다 할 분량을 짜고, 캐릭터 선생님이 그 분량을 수업하고 챙겨 주는 대학생 공부 서비스다.

- **과목별 설정과 시험 대비**: 노트 규칙 말고도 시험 형식·출제 경향을 두고, 퀴즈·플래시카드·모의고사·오답 노트를 만든다.
- **플래너 다음 단계**: 틀린 단원과 나올 확률이 높은 단원에 시간을 더 준다. 시간표 캡처 하나로 여러 과목을 한 번에 만든다.
- **캐릭터 선생님**: 그날 분량을 목소리로 수업하고 퀴즈를 내고 잔소리한다.
- **드라이브에서 파일 고르기**(Google Picker, 그다음 OneDrive)와 **Microsoft Store(MSIX) 출시**.
