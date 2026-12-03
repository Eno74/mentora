# 배포

이 저장소는 배포하지 않은 상태다. 온라인으로 올리려면 소유자만 할 수 있는 일이 있고, 이 문서는 그 목록과 순서다. 배포 파일은 대시보드의 방식을 따른다: 실행 파일(과 화면)을 `scp`로 올리고, 비밀값은 서버의 환경 파일에만 두며, systemd가 그 파일을 읽어 프로세스에 넘긴다.

두 프로그램은 서로, 그리고 대시보드와 OS 사용자·홈·환경 파일을 같이 쓰지 않는다: study는 `study`, contest-runner는 `contest`.

## 소유자가 준비할 것

| 무엇 | 어디에 쓰나 | 메모 |
|---|---|---|
| DNS `study.eno74.party` | study: 브라우저가 접속하는 주소 | Cloudflare Tunnel의 공개 호스트 이름으로 만든다(study 3). 터널이 CNAME을 만든다 |
| Google OAuth 클라이언트 | study: Google 로그인 | "웹 애플리케이션" 유형. 승인된 리디렉션 URI는 `https://study.eno74.party/api/auth/callback` 하나. 범위는 `openid`, `email`뿐이다. 대시보드의 클라이언트와 **따로** 만든다 |
| 마스터 암호화 키 | study: 사용자 API 키 암호화 | `openssl rand -base64 32`. ser8에서 만들어 그 자리에 둔다. 다른 곳으로 복사하지 않는다 |
| 허용할 Google 계정 목록 | study: 누가 로그인할 수 있나 | `STUDY_ALLOWED_EMAILS`. 처음에는 본인 주소만 |
| 대시보드 러너 토큰 | contest-runner: 대시보드 API 인증 | 대시보드 `server.env`의 `DASHBOARD_RUNNER_TOKEN`과 **같은 값**을 러너의 환경 파일에 같은 이름으로 적는다(contest-runner 3). 값은 소유자가 직접 옮긴다. 이 저장소의 어떤 것도 대시보드의 `server.env`를 읽지 않는다 |
| Claude 계정 로그인 | contest-runner: 주 백엔드(Claude Code CLI) | `contest` 사용자로 `claude`에 한 번 로그인한다(contest-runner 2). 소유자 본인의 구독 계정으로, 소유자가 직접 |
| 소유자의 LLM 키 (Deploy) | contest-runner: 대체 백엔드 | `CONTEST_FALLBACK_API_KEY`(제공자 `CONTEST_FALLBACK_PROVIDER=deploy`). 비우면 대체 백엔드 없이 돈다 |

# study

> study는 apps 계정의 rootless 컨테이너로 옮긴다(`docs/containers.md`, 옮기는 절차 `docs/study-container-cutover.md`). 옮긴 뒤에는 아래의 study 4·5단계(system 유닛, `scripts/deploy.ps1`) 대신 `deploy/podman/deploy.sh study`로 배포한다. 1~3단계(Google 클라이언트, 환경 파일의 값, 터널)와 6단계의 확인은 그대로다.

## study 1. 전용 OS 사용자와 디렉터리 (ser8, root)

study는 `study` 사용자로만 돈다. `dashboard` 사용자와 홈·파일·그룹을 같이 쓰지 않는다.

```sh
sudo useradd --create-home --shell /bin/bash study
sudo -u study mkdir -p /home/study/harness-study/data /home/study/harness-study/web
sudo chmod 700 /home/study /home/study/harness-study
```

배포 스크립트가 `ssh study@ser8`로 들어가 유닛을 다시 시작하므로, 배포하는 PC의 공개 키를 `/home/study/.ssh/authorized_keys`에 넣고 이 한 줄만 허용한다(`sudo visudo -f /etc/sudoers.d/study`):

```
study ALL=(root) NOPASSWD: /usr/bin/systemctl restart study
```

## study 2. 환경 파일과 마스터 키 (ser8, study)

```sh
sudo -u study cp deploy/study.env.example /home/study/harness-study/server.env   # 저장소에서 복사
sudo -u study chmod 600 /home/study/harness-study/server.env
sudo -u study sh -c 'umask 077; openssl rand -base64 32 > /home/study/harness-study/master.key'
```

`server.env`에 채울 값:

- `STUDY_PUBLIC_URL=https://study.eno74.party`
- `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`: 위에서 만든 클라이언트
- `STUDY_ALLOWED_EMAILS`: 허용할 주소(쉼표 구분)
- `STUDY_MASTER_KEY_FILE=/home/study/harness-study/master.key` (또는 `STUDY_MASTER_KEY`에 값을 직접. 둘 중 하나만)

마스터 키는 `data/` 밖에 있고 데이터베이스에 들어가지 않는다. **데이터베이스 백업과 마스터 키를 같은 곳에 보관하지 않는다.** 둘이 같이 새면 저장된 사용자 키가 풀린다. 마스터 키를 잃으면 저장된 사용자 키는 복구할 수 없고, 각 사용자가 설정에서 키를 다시 저장하면 된다(노트와 자료는 그대로다).

## study 3. 터널

study는 `127.0.0.1:8091`에서만 듣는다. 대시보드처럼 tailnet 주소에 묶지 않는다.

- 권장: `study` 사용자의 `systemctl --user` 서비스로 **별도 터널**을 만들고(대시보드의 `cloudflared` 구성과 같은 방식, linger 켬) 공개 호스트 이름 `study.eno74.party` → `http://127.0.0.1:8091`을 건다. 대시보드의 터널·토큰과 섞이지 않는다.
- 대안: 대시보드의 터널 `ser8-dashboard`에 공개 호스트 이름을 하나 더 건다. 동작은 같지만 study의 입구가 `dashboard` 사용자의 프로세스가 된다.

서버는 cloudflared가 붙이는 `CF-Connecting-IP`를 loopback에서 온 연결에서만 믿는다(요청 수 제한의 기준).

## study 4. 유닛 설치 (ser8, root)

```sh
sudo cp deploy/study.service /etc/systemd/system/study.service
sudo systemctl daemon-reload
sudo systemctl enable study
```

유닛은 프로세스를 가둔다: 다른 홈 디렉터리(`/home/dashboard` 포함)는 보이지 않고, 자기 디렉터리는 읽기 전용이며 `data/`만 쓸 수 있다. 사설 대역과 tailnet 대역(100.64.0.0/10)으로는 패킷이 나가지 않으므로 대시보드(`100.88.225.5:8090`)에 닿을 수 없다.

## study 5. 배포 (Windows PowerShell, 저장소 루트)

```powershell
powershell -ExecutionPolicy Bypass -File scripts/deploy.ps1
# PowerShell 7: pwsh -File scripts/deploy.ps1
```

기본 인자: `-SshHost study@ser8 -RemoteDir /home/study/harness-study -Binary study-linux-amd64 -Unit study -GoArch amd64`

1. `npm --prefix web run build` → `web/dist`
2. `GOOS=linux CGO_ENABLED=0 go build ./cmd/study` (**`dev` 태그 없이**. 스크립트는 테스트 로그인 경로가 든 실행 파일을 올리지 않고 멈춘다)
3. `<Binary>.new`, `web/dist.new`로 올린 뒤 ssh 한 번으로 교체 → `sudo -n systemctl restart study` → `systemctl is-active`

`server.env`, `master.key`, `data/`는 건드리지 않는다. 실행 중이던 작업은 재시작할 때 대기열로 돌아가 이어서 돈다.

## study 6. 배포 뒤 확인

- `systemctl is-active study`, 문제가 있으면 `journalctl -u study -n 50`. 로그에는 키·토큰·제공자 응답 본문이 남지 않는다.
- `https://study.eno74.party`에서 Google 로그인 → 설정에서 키 저장 → 과목 만들기 → 자료 올리기 → 요약 → 노트 읽기.
- 허용 목록에 없는 계정으로 로그인하면 "허용 목록에 없는 주소"라고 나오는지.

# contest-runner

한 번 돌고 끝나는 프로그램이고 타이머가 5분마다 부른다. 받는 연결이 없으므로 DNS도 터널도 필요 없다.

## contest-runner 1. 전용 OS 사용자와 디렉터리 (ser8, root)

```sh
sudo useradd --create-home --shell /bin/bash contest
sudo -u contest mkdir -p /home/contest/harness-contest/state
sudo chmod 700 /home/contest /home/contest/harness-contest
```

배포 스크립트가 `ssh contest@ser8`로 실행 파일을 올리므로 배포하는 PC의 공개 키를 `/home/contest/.ssh/authorized_keys`에 넣는다. `sudo` 권한은 주지 않는다(다시 시작할 것이 없다. 타이머의 다음 실행이 새 실행 파일을 쓴다).

## contest-runner 2. Claude Code CLI 설치와 로그인 (ser8, contest 사용자로, 소유자가 직접)

```sh
sudo -iu contest
# Claude Code 공식 문서의 방법으로 설치한다. 설치 뒤 실행 파일은 ~/.local/bin/claude 에 있다.
claude auth login        # 화면의 안내대로 소유자의 Claude 계정으로 로그인
claude auth status       # "loggedIn": true 인지 확인
exit
```

- 러너는 이 로그인 정보(`/home/contest/.claude` 아래)를 읽지도, 복사하지도, API 호출에 쓰지도 않는다. 수정하지 않은 `claude` 실행 파일만 그것을 쓴다.
- 러너는 CLI를 내장 도구를 모두 끈 채 모델로만 부른다(README의 contest-runner 절). CLI의 자동 업데이트는 러너가 띄울 때 꺼 두므로, 업데이트는 `sudo -iu contest claude update`로 직접 한다.
- 약관에서 볼 곳: Claude Code 문서의 [Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)는 최종 사용자가 수정하지 않은 Claude Code 실행 파일에 자기 구독으로 로그인하는 것을 막지 않는다고 적고, 구독 로그인은 Claude Code의 통상적인 사용을 위한 것이며 요금제의 사용량 한도는 개인의 통상적인 사용을 전제로 한다고 적는다. 타이머가 자동으로 부르는 이 구성이 거기에 맞는지는 소유자가 판단한다. 이 로그인으로 다른 사람의 요청을 처리하지 않는다(study가 사용자마다 자기 키를 쓰는 이유다).

## contest-runner 3. 환경 파일 (ser8, root)

```sh
sudo install -d -m 700 /etc/harness
sudo install -m 600 deploy/contest-runner.env.example /etc/harness/contest-runner.env   # 저장소에서 복사
sudoedit /etc/harness/contest-runner.env
```

채울 값:

- `CONTEST_DASHBOARD_URL=https://dash.eno74.party`
- `DASHBOARD_RUNNER_TOKEN`: 대시보드 `server.env`에 있는 것과 같은 값
- `CONTEST_CLAUDE_BIN=/home/contest/.local/bin/claude`
- `CONTEST_FALLBACK_PROVIDER=deploy`, `CONTEST_FALLBACK_API_KEY`: 소유자의 Deploy Secret Key(대체 백엔드). `CONTEST_FALLBACK_MODEL`은 비우면 `deepseek-ai/deepseek-v4.1-flash-1017`(그림도 읽는다). 예전 `CONTEST_DEEPSEEK_API_KEY`·`CONTEST_DEEPSEEK_MODEL` 줄은 지운다: 남아 있으면 러너가 시작하지 않는다
- `CONTEST_DENY_HOSTS=study.eno74.party` (러너가 가져오지 않을 소유자의 다른 공개 서비스. 대시보드 호스트는 자동으로 들어간다)

이 파일은 대시보드·study의 방식과 달리 **root 소유(600)이고 러너의 홈 밖에 있다.** systemd가 러너 사용자로 내려가기 전에 읽어 환경변수로 넘기므로, 러너 사용자도, 러너가 그 사용자로 띄우는 Claude CLI도 파일을 열 수 없다. 러너는 시작할 때 자기 환경변수와 메모리를 같은 사용자의 다른 프로세스가 읽지 못하게 막는다.

대시보드 주소로 tailnet 주소(`http://100.88.225.5:8090`)를 쓰고 싶으면 유닛에 `IPAddressAllow=100.88.225.5`를 더해야 한다. 권장은 공개 주소다: 그러면 러너의 cgroup에서는 tailnet 대역 전체가 커널에서 막힌 채로 남는다.

## contest-runner 4. 유닛과 타이머 설치 (ser8, root)

```sh
sudo cp deploy/contest-runner.service deploy/contest-runner.timer /etc/systemd/system/
sudo systemctl daemon-reload
```

타이머는 첫 실행을 확인한 뒤(6) 켠다. 유닛이 하는 일: 다른 홈 디렉터리(`/home/dashboard`, `/home/study` 포함)를 보이지 않게 하고, 실행 파일 디렉터리는 읽기 전용에 `state/`만 쓸 수 있게 하며, 사설 대역과 tailnet 대역으로 가는 패킷을 막고, 실행 전체에 메모리 2GB·태스크 200개·75분 한도를 걸고, 실행이 끝나면 남은 프로세스를 모두 정리한다.

## contest-runner 5. 배포 (Windows PowerShell, 저장소 루트)

```powershell
powershell -ExecutionPolicy Bypass -File scripts/deploy.ps1 -Target contest-runner
```

기본 인자: `-SshHost contest@ser8 -RemoteDir /home/contest/harness-contest -Binary contest-runner-linux-amd64 -GoArch amd64`. `dev` 태그 없이 빌드하고, 개발용 스위치(`CONTEST_DEV_`)가 든 실행 파일이면 올리지 않고 멈춘다. 환경 파일과 `state/`는 건드리지 않는다.

## contest-runner 6. 첫 실행 확인, 그리고 타이머 켜기 (ser8, root)

이 유닛은 실제로 띄워 본 적이 없다. 특히 Claude CLI가 유닛의 격리 옵션 아래에서 도는지는 첫 실행에서 처음 확인된다.

```sh
sudo systemctl start contest-runner.service      # 한 번 실행하고 끝날 때까지 기다린다
journalctl -u contest-runner -n 30
```

1. 대시보드 공모전 화면의 러너 상태가 `claude-code`, 쉬는 중, CLI 로그인됨(만료 시각)으로 보이는지.
2. 대시보드에서 공모전 하나에 brief를 요청하고 한 번 더 실행한다. brief가 저장되고 만든 백엔드가 `claude-code`로 보이는지.
3. 상태가 `error`이거나 백엔드가 `deploy`(이유 `error`)로 보이고 로그에 `Claude Code CLI 실행에 실패`가 있으면, CLI가 유닛 안에서 뜨지 못한 것이다. `sudo -iu contest claude auth status`가 되는지 먼저 보고, 되면 유닛의 격리 옵션을 `RestrictAddressFamilies`, `ProtectProc`, `PrivateDevices`, `BindReadOnlyPaths` 순으로 하나씩 빼 가며 원인을 찾는다.
4. 다 되면 `sudo systemctl enable --now contest-runner.timer`.

로그인된 CLI가 정말 아무 동작도 못 하는지 직접 보려면(선택. Go와 이 저장소가 있는 곳에서 `contest` 사용자로): `HARNESS_CLAUDE_LIVE=1 scripts/test.sh -run TestLiveProgramCannotAct ./internal/llm/claudecli/`. 모델에게 명령 실행·파일 읽기·주소 열기를 시키고, 표식 파일이 생기지 않았는지 본다. 모델 호출 한 번을 쓴다.

## 운영 메모

- **백업은 아직 없다.** 대시보드와 달리 study 서버가 데이터베이스를 스스로 복사하지 않는다. 필요하면 `data/study.db`(`sqlite3 study.db ".backup ..."`)와 `data/materials/`를 같이 백업한다. contest-runner에는 백업할 것이 없다(brief는 대시보드에 있다).
- study를 모두에게 열 때는 `STUDY_ALLOWED_EMAILS=*`로 바꾸고 다시 시작한다. 목록에서 뺀 계정은 다시 시작한 뒤 바로 접근을 잃는다(세션도, 위젯 토큰도).
- Google 로그인은 실제 Google로 확인한 적이 없다(OAuth 클라이언트가 없었다). 로컬에서는 Google을 흉내 낸 테스트 서버로만 흐름을 확인했다. 첫 배포에서 로그인이 안 되면 리디렉션 URI가 위 주소와 글자 하나까지 같은지 먼저 본다.
- Claude 로그인이 만료되면 대시보드의 러너 상태에 `not-signed-in`이 보이고 대체 백엔드(`deploy`)가 대신 쓴다(키가 없으면 `error`). `sudo -iu contest claude auth login`으로 다시 로그인하면 다음 실행부터 돌아온다. 사용량 한도에 걸렸을 때도 같다: 한도가 풀리면 저절로 돌아온다.
- 러너를 멈추려면 `sudo systemctl disable --now contest-runner.timer`. 대시보드는 30분 뒤부터 "보고 없음"으로 보여 준다.
- 러너가 대시보드에 보내는 것은 brief와 자기 상태뿐이다. 토큰, 키, Claude 계정의 이메일·조직·구독 종류는 보내지 않는다.
- ser8에서 이 저장소의 테스트를 돌릴 일이 있으면 `scripts/test.sh`로만 돌린다(README의 '자식 프로세스와 테스트 한도'). 2026-11-25에 한도 없이 돌린 테스트 하나가 이 기계의 메모리를 다 썼다.
