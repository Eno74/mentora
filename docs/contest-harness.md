# contest-harness: Autocontest-Harness를 격리된 컨테이너로 돌리기 (전용 VM, `contest` 계정)

[Autocontest-Harness](https://github.com/Eno74/Autocontest-Harness)(Rust CLI `ach`와 omp 에이전트 세션)를 전용 VM에서 `contest` 계정의 rootless Podman 컨테이너로 돌린다. VM은 Oracle Cloud의 arm64 기계(1 OCPU, 메모리 6GB, 디스크 100GB, Ubuntu 24.04)이고 이 컨테이너 말고는 아무것도 돌리지 않는다. 포크는 고치지 않고, 정해 둔 커밋(v0.9.0, `e5dc79d`)을 이미지 안에서 빌드한다. 컨테이너 방식과 배포 스크립트는 ser8의 서비스들과 같고(`docs/containers.md`), 파일은 `deploy/podman/contest-harness/`에 있다.

**ser8의 `contest` 계정에 올리는 방식은 쓰지 않는다.** 처음에는 그렇게 하려 했으나(PR #7), ser8에는 다른 서비스와 LAN과 tailnet이 있고 이 컨테이너의 에이전트는 조종될 수 있다고 본다. 전용 VM에는 닿을 것이 없다. ser8에서는 준비 스크립트를 돌린 적이 없고 uid 규칙, 유닛, 이미지 어느 것도 넣지 않았으므로 되돌릴 것도 없다. ser8용이던 파일(`setup.sh`, `contest-egress.nft`)은 VM용으로 바꿨다. ser8용 판은 커밋 `69b83a3`에 남아 있다.

- 명령은 모두 ser8에서 eno74가 저장소 루트에서 실행한다. ser8에서 root로 하는 일은 없다. VM에서 root가 필요한 일은 VM의 관리자 로그인(`ubuntu`, 암호 없는 sudo)으로 한다.
- VM 준비와 배포는 끝나 있다(**eno74**, 2026-12-04). 남은 것은 GitHub 토큰과 모델 로그인이다(**소유자**, [3](#3-github-조직과-토큰-소유자)과 [4](#4-설정과-로그인-소유자)).
- 저장소와 이미지에는 토큰, 로그인 정보, API 키, VM의 주소가 없다.

## 무엇이 어디서 도는가

| 무엇 | 어디 | 메모 |
|---|---|---|
| VM | ssh 이름 `contest-vm` | 주소, 로그인, 키는 배포하는 사람의 `~/.ssh/config`에만 있다(아래). 들어오는 연결은 클라우드의 보안 목록이 ser8의 공개 주소에서 오는 TCP 22만 받는다. Tailscale은 깔지 않는다 |
| 계정 | VM의 `contest` (uid 1006) | 로그인 셸, 암호, ssh 키가 없다. 관리자 로그인에서 `sudo -u contest`로만 쓴다. linger가 켜져 있어 부팅하면 컨테이너가 뜬다 |
| 이미지 | `deploy/podman/contest-harness/Containerfile` | VM에서 빌드한다(arm64). 베이스 이미지는 digest, 포크는 커밋, omp와 rhwp는 버전과 SHA-256으로 고정. `ach`, omp, git, gh, tmux, 그리고 문서 도구(rhwp, LibreOffice, 한글 글꼴, poppler, pypdf·reportlab. 아래 [문서와 최종 제출본](#문서와-최종-제출본-documents)). 사용자 `contest`(65532) |
| 컨테이너 | `contest-harness.container` → 사용자 유닛 `contest-harness.service` | 준비만 하고 잠들어 있는 상주 컨테이너. 일은 밖에서 `podman exec`로 시킨다 |
| 정기 실행 | `contest-harness-autorun.timer` → `contest-harness-autorun.service` | 6시간마다(00·06·12·18시) `podman exec contest-harness ach autorun`. 2026-12-05 현재 꺼져 있다: 게이트는 소유자가 [대시보드 명령](#대시보드-명령-dashboard-command)의 `gate`로 시킬 때만 돈다 |
| 데이터 | VM의 `/home/contest/contest-harness/data` → 컨테이너의 `/data`(= `$HOME`) | 유일한 마운트. omp 로그인, git·gh 설정, 하네스 체크아웃(`/data/contests/Contest-Harness`, 그 안의 `data/`에 설정·레지스트리·프로필), 공모전 폴더(`/data/contests/<이름>`) |
| GitHub 토큰 | podman secret `contest-harness-gh-token` → 환경변수 `GH_TOKEN` | 전용 조직에만 쓸 수 있는 fine-grained 토큰. 지금은 토큰이 아닌 자리 표시 값이 들어 있다(3단계에서 바꾼다) |
| egress 규칙 | `contest-harness-egress.nft`(컨테이너의 네트워크 네임스페이스), `contest-egress.nft`(VM, uid 1006) | 아래 [격리](#격리) |
| VM 준비 | `setup.sh` (VM에서 root로) | 패키지, 자동 보안 업데이트, 계정, egress 규칙, linger, 데이터 디렉터리, 대시보드 내보내기와 명령. 아래 [1](#1-vm-준비-eno74-한-번) |
| 대시보드 내보내기 | VM의 계정 `contest-export`, `/usr/local/bin/contest-export` | ser8의 대시보드가 ssh로 하네스 상태를 JSON으로 읽어 간다. 그 키로는 이 명령 하나만 실행된다. 아래 [대시보드 내보내기](#대시보드-내보내기-dashboard-export) |
| 대시보드 명령 | VM의 계정 `contest-command`, `/usr/local/bin/contest-command` | ser8의 대시보드가 ssh로 소유자의 명령(답, 승인, 하지 않기, 실행, 게이트, 멈춤)을 JSON으로 보낸다. 그 키로는 이 명령 하나만 실행된다. 아래 [대시보드 명령](#대시보드-명령-dashboard-command) |
| 세션의 규칙 | `local-rules.md` → 컨테이너의 `data/local-rules.md` | 포크의 에이전트가 제 규칙보다 먼저 읽는 이 배포의 규칙: 문서를 변환·검수하는 법, 승인 전에 개인 항목과 서명을 넣는 순서. 컨테이너가 시작할 때마다 이미지의 것으로 덮인다 |
| 소유자의 제출 정보 | VM의 `/home/contest/contest-harness/data/owner/` → 컨테이너의 `/data/owner/` | `submission.md`(이름, 연락처 등)와 `signature.png`. 소유자가 쓴다(`owner-details.sh`). **컨테이너의 에이전트가 읽을 수 있다.** 아래 [소유자의 제출 정보](#소유자의-제출-정보-the-owners-details) |

### VM에 닿는 길

`deploy.conf`와 이 문서는 VM을 `contest-vm`이라는 ssh 이름으로만 부른다. 배포하는 계정(ser8의 eno74)의 `~/.ssh/config`에 그 이름을 적는다. 이 파일은 저장소 밖에 있다.

```
Host contest-vm
    HostName <VM의 공개 주소>
    User ubuntu
    IdentityFile ~/.ssh/<VM용 키>
    IdentitiesOnly yes
```

VM의 contest로 명령을 실행할 때 쓰는 함수(ser8의 셸에서). contest에는 로그인이 없어서, 관리자로 들어가 `sudo -u`로 바꾼다.

```sh
# ${@@Q}: ssh는 인자를 이어 붙여 저쪽 셸에 넘기므로, 따옴표를 다시 입혀 보낸다
vm()  { ssh contest-vm sudo -H -u contest env -C / XDG_RUNTIME_DIR=/run/user/1006 "${@@Q}"; }
vmt() { ssh -t contest-vm sudo -H -u contest env -C / XDG_RUNTIME_DIR=/run/user/1006 "${@@Q}"; }   # 터미널이 필요한 것
c()   { vm podman exec contest-harness "$@"; }
ct()  { vmt podman exec -it contest-harness "$@"; }
```

### 고른 것과 이유

- **전용 VM** (ser8의 계정이 아니라). 위에 적은 대로다. VM에서 ser8으로 가는 길은 없다: VM에는 Tailscale이 없고, ser8의 주소 가운데 VM이 닿을 수 있는 것은 인터넷의 누구나 닿는 공개 주소뿐이다. 반대 방향은 ssh 하나다.
- **VM에서 빌드** (ser8에서 빌드해 보내지 않고). VM은 arm64이고 ser8은 x86-64다. ser8에서 만들려면 에뮬레이션으로 Rust를 빌드해야 하고, VM에서는 제 아키텍처로 6분 안에 빌드된다([확인한 것](#확인한-것)). `Containerfile`은 두 아키텍처에서 다 빌드된다(CI는 x86-64).
- **로그인 없는 계정.** contest로는 ssh로 들어올 수 없다. 배포 스크립트도 관리자 로그인으로 들어가 `sudo -u contest`로 일한다(`deploy.conf`의 `RUN_AS`).
- **`workspace: "headless"`** (tmux가 아니라). 컨테이너에는 화면을 보는 사람이 없다. headless 세션은 한 번 실행 명령(`omp -p`)이라 일이 끝나면 프로세스가 끝나고, tmux 세션처럼 입력을 기다리며 메모리 한도 안에 남아 있지 않는다. 출력은 공모전 폴더의 `.harness/session.log`에 남고 `ach peek`으로 본다. 세션 안에서 답해야 하는 공모전(콘셉트 카드 선택 등)은 headless로 진행하지 못한다. 그런 공모전을 돌리게 되면 `ach config set workspace tmux`로 바꾼다(tmux는 이미지에 들어 있고, `ct tmux attach -t contest-harness`로 붙는다).
- **정기 실행은 systemd 사용자 타이머** (`schedule.scheduler: "cron"`으로 `ach schedule install`을 하는 대신). 컨테이너에 cron 데몬을 두지 않아도 되고, 일정이 컨테이너 밖에 있어 에이전트가 고칠 수 없으며, 실행 기록이 journald에 남는다. 설정의 `schedule.scheduler`는 `"cron"`으로 적어 두었다(Orca automation을 쓰지 않는다는 뜻). crontab은 설치하지 않으므로 `ach doctor`는 `schedule: cron에 정기 실행이 없다`고 경고한다. 정상이다.
- **상주 컨테이너.** headless 세션은 `ach launch`가 띄운 백그라운드 프로세스라, 실행이 끝나면 사라지는 한 번짜리 컨테이너에서는 살아남지 못한다.

### 설정 템플릿

`deploy/podman/contest-harness/config.json`이 첫 시작 때 `data/config.json`이 된다(이미 있으면 그대로 둔다). 포크의 기본값과 다른 값만 적었다.

| 키 | 값 | 이유 |
|---|---|---|
| `github_org` | `"eno74-contests"` | 공모전 저장소만 두는 전용 조직. `ach route`가 여기에 저장소를 만들고, 토큰은 이 조직에만 쓸 수 있다(3단계) |
| `runner`, `workspace` | `"omp"`, `"headless"` | 위 |
| `auto_launch` | `false` | 정기 실행이 공모전 세션을 띄우지 않는다. 수집·게이트·보드만 한다 |
| `max_running`, `max_workers` | `1`, `1` | 메모리 4.5GB 안에서 공모전 하나, 워커 하나 |
| `ram_reserve_gb` | `1.5` | 포크 기본값 8은 VM의 메모리보다 크다. 컨테이너 안의 `MemAvailable`은 VM 전체의 값이라, 컨테이너 한도 밖의 몫(6GB − 4.5GB)을 뺀다 |
| `ram_gb_per_worker` | `2` | 남는 예산(3.5GB 안팎)에서 워커가 하나만 나오게 한다. `max_workers`를 올려도 메모리 쪽 계산은 1에 머문다 |
| `gate_batch` | `4` | 정기 실행 한 번에 병렬로 게이트하는 수의 상한(포크 기본값 16). 처음에는 작게 |
| `schedule` | `cron: "0 */6 * * *"`, `scheduler: "cron"`, `scout_hours: "0-5"` | 타이머와 같은 시각. 00시 실행만 웹 검색(`ContestScout`)까지 한다. 컨테이너의 시간대는 VM과 같고, VM의 시간대는 `setup.sh`가 `Asia/Seoul`로 맞춘다 |
| `delegation.enabled` | `false` | 제출 승인을 위임하지 않는다 |

바꿀 때는 `c ach config set <키> <값>`을 쓴다. 메모리 값은 `ach capacity`의 권장 워커 수에만 쓰이고 세션 시작을 막지 않는다. 막는 것은 `max_running`과 컨테이너의 한도다.

## 격리

컨테이너 안의 에이전트는 셸을 쓰고, 모르는 사람이 쓴 웹 페이지와 첨부 파일을 읽는다. 프롬프트 인젝션으로 조종될 수 있다고 보고, 조종되어도 닿을 수 있는 곳을 좁힌다.

| 무엇 | 어떻게 |
|---|---|
| 기계 | 전용 VM. 소유자의 다른 서비스, LAN, tailnet과 같은 기계나 같은 망에 있지 않다 |
| 권한 | rootless Podman, 컨테이너 안에서도 root가 아닌 사용자(65532), `DropCapability=ALL`, `NoNewPrivileges=true`, 읽기 전용 루트 파일 시스템 |
| 자원 | 메모리 4500MB(swap 없음. VM의 6GB 가운데 나머지는 VM 자신과 sshd, 업데이트 몫), 프로세스·스레드 1024개, CPU 1개(VM의 전부). 컨테이너 전체(모든 세션과 그 자식)에 걸린다. VM의 메모리가 모자라면 컨테이너 안이 먼저 죽는다: 컨테이너가 띄운 것과 정기 실행이 띄운 것은 `oom_score_adj` 500으로 돈다(손으로 `podman exec`한 것은 부른 셸의 값을 물려받는다) |
| 파일 | 마운트는 `/data` 하나. 다른 홈 디렉터리, podman·docker 소켓, 환경 파일은 없다 |
| 네트워크 | 공개 인터넷만. 아래 |
| GitHub | 전용 조직 하나에만 쓸 수 있는 토큰. 소유자의 다른 저장소에는 닿지 않는다 |
| 모델 로그인 | 컨테이너의 데이터 볼륨에만 있다. ser8의 로그인과 무관하다 |
| VM | 보안 업데이트를 매일 스스로 설치하고, 재시작이 필요하면 05:30에 재시작한다. 열린 포트는 sshd 하나(rpcbind는 껐다) |

### egress

pasta만으로 닿지 않는 것은 VM의 loopback과 VM 자신의 주소뿐이다. 그 밖으로 나가는 패킷은 막지 않는다. 규칙을 넣기 전의 컨테이너에서 인스턴스 메타데이터 서비스(`169.254.169.254`)가 200으로 답했고, 인스턴스의 신원 인증서까지 내주었다([확인한 것](#확인한-것)). VCN(`10.0.0.0/16`)에는 지금 다른 기계가 없지만 생기면 거기로도 나간다. 그래서 두 겹으로 막는다.

1. **컨테이너의 네트워크 네임스페이스 안** (`contest-harness-egress.nft`, root 필요 없음). 유닛이 컨테이너를 띄운 직후 `podman unshare nsenter … nft -f`로 넣는다. link-local(`169.254/16`), 사설 대역(`10/8`, `172.16/12`, `192.168/16`), tailnet 대역(`100.64/10`), 멀티캐스트·브로드캐스트, IPv6의 `fc00::/7`·`fe80::/10`·`ff00::/8`로 가는 패킷을 버린다. 컨테이너 안의 어떤 프로세스도 `CAP_NET_ADMIN`이 없어 이 규칙을 바꾸지 못한다. 규칙을 넣지 못하면 유닛이 실패하고 컨테이너는 내려간다. 정기 실행 유닛은 실행 직전에 규칙을 다시 넣는다(`podman restart`처럼 systemd를 거치지 않고 컨테이너를 다시 띄워 네임스페이스가 새로 생긴 경우에도 규칙이 있게 한다).
2. **VM, 계정 전체** (`contest-egress.nft`, `setup.sh`가 root로 설치). uid 1006이 같은 대역과 VM의 loopback(`127/8`, `::1`)으로 보내는 것을 모두 버린다. 컨테이너가 나가는 연결은 VM에서 pasta의 소켓이고 pasta는 contest로 돌기 때문에, 1의 규칙이 없거나 컨테이너를 벗어난 프로세스에도 걸린다. 예외는 없다: 이 계정은 VM의 이름 풀이를 쓰지 않고(컨테이너는 공개 서버에 묻고, 이미지는 받아 오지 않는다), 밖에서 이 계정으로 들어오는 연결도 없다. `contest-egress.service`가 부팅 때 contest의 사용자 관리자보다 먼저 넣는다.

VM 자신의 주소(VCN의 사설 주소)는 막는 대역 안에 있다. 컨테이너 안의 `127.0.0.1`은 컨테이너 자신이다.

이름 풀이는 유닛에 적은 공개 서버(`1.1.1.1`, `9.9.9.9`)로 한다. VM의 설정을 물려받으면 link-local 주소의 클라우드 이름 서버(막힌다)와 VCN 이름의 검색 도메인이 들어온다. 같은 이유로 `/etc/hosts`도 VM 것을 복사하지 않고 이미지의 것을 쓴다(`--no-hosts`).

### 막지 못하는 것

- **공개 인터넷으로 내보내기.** 공개 인터넷은 열려 있으므로, 조종된 에이전트는 컨테이너 안에서 읽을 수 있는 것을 밖으로 보낼 수 있다. 읽을 수 있는 것: GitHub 토큰(`GH_TOKEN`), omp의 모델 로그인 정보, `data/profile.md`, 공모전 폴더, 그리고 **소유자의 제출용 개인정보와 서명 이미지**(`/data/owner/submission.md`, `/data/owner/signature.png`). 마지막 둘은 소유자가 위험을 알고 받아들인 것이다(2026-12-11): 에이전트가 승인 전에 서명본을 만들려면 읽어야 하고, 읽을 수 있는 것은 새어 나갈 수 있다. 서명 이미지는 한 번 새면 되돌릴 수 없다. 그래서 토큰은 전용 조직으로 좁히고, 그 조직에는 공모전 저장소만 두며, 개인정보는 git에 들어가지 않는 곳(`/data/owner/`, 공모전 폴더의 `.private/`)에만 둔다. `data/profile.md`의 `## 제출용 개인정보` 절은 쓰지 않고 비워 둔다. 모델 로그인은 유출을 의심하면 제공자 쪽에서 세션을 끊는다.
- **VM의 공개 주소로 하는 일.** 조종된 에이전트가 내보내는 요청은 이 VM의 주소에서 나간다. 남용되면 그 주소가 차단되거나 클라우드 계정에 통지가 온다. VM을 지우고 새로 만들면 주소가 바뀐다.
- **디스크.** 데이터 볼륨에는 용량 한도가 없고 VM의 루트 파일 시스템(100GB)을 같이 쓴다. 가득 차면 이 VM의 하네스가 멈추고 업데이트가 설치되지 않는다. 다른 서비스는 이 VM에 없다. `ssh contest-vm df -h /`로 본다.
- **소유자의 공개 주소.** 공개 이름으로 열린 서비스(터널 뒤의 대시보드·study)는 인터넷의 누구에게나 보이는 만큼 컨테이너에서도 보인다. 그 서비스들의 로그인이 막는다.
- **`ach`의 승인 관문.** 포크의 문서대로 안전장치이지 샌드박스가 아니다. 컨테이너 안의 에이전트는 `ach`와 같은 사용자라 `data/`를 직접 고칠 수 있다. 제출 같은 바깥 행동을 막는 것은 위의 격리와, 에이전트가 가진 자격(토큰 하나)뿐이다.
- **VM의 관리자 키.** `contest-vm`으로 들어가는 키를 가진 계정(ser8의 eno74)은 VM의 root이고, contest의 파일(토큰과 모델 로그인 포함)을 읽을 수 있다. ser8의 `apps` 계정과 같은 관계다.

## 0. 미리 보기 (eno74)

```sh
git switch main && git pull
git archive HEAD deploy/podman/contest-harness | ssh contest-vm 'rm -rf contest-harness-setup && mkdir contest-harness-setup && tar -x -C contest-harness-setup --strip-components=3'
ssh contest-vm sudo bash contest-harness-setup/setup.sh --dry-run   # 바꿀 것만 보여 준다. 준비가 끝난 VM에서는 ok만 나온다
deploy/podman/deploy.sh contest-harness --dry-run
```

`setup.sh`는 ser8에서 돌리는 것이 아니다. ser8에서 돌리면 로그인이 있는 `contest` 계정을 보고 아무것도 바꾸지 않은 채 멈춘다.

## 1. VM 준비 (eno74, 한 번)

```sh
ssh contest-vm sudo bash contest-harness-setup/setup.sh
```

스크립트가 하는 일(하나하나 출력하고, 이미 되어 있으면 `ok`만 출력한다. 다시 돌려도 된다):

1. 패키지: `podman`, `passt`(pasta), `uidmap`, `nftables`, `unattended-upgrades`, `python3`(내보내기·명령 프로그램), `logrotate`(명령의 감사 로그).
2. `/etc/apt/apt.conf.d/52contest-harness-upgrades.conf`와 apt 타이머: 보안 업데이트를 매일 설치하고, 재시작이 필요한 업데이트(커널 등)가 있으면 05:30에 VM을 재시작한다. 00시 실행은 그때 끝나 있고(5시간 한도) 06시 실행은 아직이다. 재시작하면 컨테이너는 부팅 때 다시 뜬다. 그때 돌던 공모전 세션은 끝나고 `ach recover`로 다시 연다.
3. rpcbind를 끈다. NFS를 쓰지 않는데 모든 주소에서 듣고 있다.
4. 시간대를 `Asia/Seoul`로 한다. 타이머의 시각과 컨테이너의 시계가 이 시간대를 따른다.
5. 계정 `contest`(uid 1006): 로그인 셸, 암호, 키 없이 만든다.
6. `/etc/subuid`·`/etc/subgid`에 contest의 범위가 없으면 더한다(보통 `useradd`가 넣는다).
7. `/etc/harness/contest-egress.nft`와 `/etc/systemd/system/contest-egress.service`를 설치하고 켠다.
8. contest의 linger를 켠다.
9. `/home/contest/contest-harness/data`(700, contest)를 만든다.
10. podman secret `contest-harness-gh-token`이 없으면 자리 표시 값으로 만든다. 유닛은 이 secret이 있어야 뜨고, 토큰은 소유자가 만들 것이기 때문이다. 이미 있는 secret은 읽지도 바꾸지도 않는다.
11. 대시보드 내보내기: 계정 `contest-export`, `/usr/local/bin/contest-export`, `/etc/sudoers.d/contest-export`. 키는 `--export-key`를 줄 때만 넣는다([대시보드 내보내기](#대시보드-내보내기-dashboard-export)).
12. 대시보드 명령: 계정 `contest-command`, `/usr/local/bin/contest-command`, `/etc/sudoers.d/contest-command`, 결과를 두는 `/var/lib/contest-command/state`(contest, 700), 감사 로그 `/var/log/contest-command/audit.log`(디렉터리는 root, 파일은 `contest-command:adm` 640. 이미 있는 로그는 바꾸지 않는다)와 `/etc/logrotate.d/contest-command`. 키는 `--command-key`를 줄 때만 넣는다([대시보드 명령](#대시보드-명령-dashboard-command)).

끝에 스크립트가 root와 contest로 연결을, contest-export로 내보내기를, contest-command로 명령 프로그램을 시험하고, 결과가 다르면 실패로 끝난다:

```
root     127.0.0.1:22        open     expected: open
contest  127.0.0.1:22        blocked  expected: blocked
root     169.254.169.254:80  open     expected: open on a cloud VM
contest  169.254.169.254:80  blocked  expected: blocked
contest  example.com:443     open     expected: open
export   sudo, other command refused  expected: refused
export   /usr/local/bin/contest-export json     expected: json (error: container_unavailable before the first deploy)
command  sudo, other command refused  expected: refused
command  /usr/local/bin/contest-command bad_request expected: bad_request (an empty request, as the account and as contest)
```

## 2. 배포 (eno74)

```sh
deploy/podman/deploy.sh contest-harness
```

커밋된 파일을 VM에 보내 거기서 이미지를 빌드하고(관리자 로그인의 rootless Podman. 처음에는 11분쯤 걸리고, 그 뒤에는 포크의 커밋이 그대로면 캐시를 써서 배포 전체가 3분쯤이다), contest로 옮기고, 유닛·egress 규칙·타이머 파일을 설치하고, 컨테이너를 띄워 `ach config get workspace`가 답하는지 본다. 첫 시작 때 컨테이너가 데이터 볼륨에 하네스 체크아웃을 놓고, 설정 템플릿을 `data/config.json`으로 넣고, `ach init`과 `ach install`(omp 확장 연결)을 한다.

타이머는 배포가 설치만 한다. 한 번 켜 두면 다음 배포 뒤에도 켜져 있다:

```sh
vm systemctl --user enable --now contest-harness-autorun.timer
vm systemctl --user list-timers contest-harness-autorun.timer
```

`auto_launch`가 `false`이므로 정기 실행은 수집, 게이트, 보드까지만 한다. 모델 로그인(4단계) 전에는 실행마다 omp가 모델을 찾지 못해 몇 초 만에 실패로 끝난다(`No default model selected`, `systemctl --user status`에 `failed`. 수집도 하지 않는다). 로그인하면 다음 실행부터 수집과 게이트를 한다.

격리 확인(값은 [확인한 것](#확인한-것)의 표와 같아야 한다):

```sh
for u in http://169.254.169.254/opc/v2/instance/ http://10.0.0.1/ http://100.100.100.100/ http://127.0.0.1:22/ https://example.com/; do
  c curl -sS -o /dev/null -m 5 -w '%{http_code}\n' $u 2>&1 | tail -1      # 000 000 000 000 200
done
c sh -c 'id -u; grep -E "CapEff|NoNewPrivs" /proc/self/status; cat /sys/fs/cgroup/memory.max /sys/fs/cgroup/pids.max /sys/fs/cgroup/cpu.max'
vm sh -c 'podman unshare nsenter -t "$(podman inspect -f {{.State.Pid}} contest-harness)" -n nft list table inet contest_egress'
ssh contest-vm sudo nft list table inet contest_egress
```

## 3. GitHub 조직과 토큰 (소유자)

하네스는 `ach route` 때 공모전마다 private 저장소를 만들고 push한다. 그 일만 할 수 있는 토큰을 준다.

1. 공모전 저장소만 두는 **전용 조직** `eno74-contests`를 쓴다(만들어져 있고, 설정 템플릿의 `github_org`가 이 이름이다). 조직 설정에서 fine-grained personal access token을 허용한다.
2. fine-grained 토큰을 만든다. Resource owner: `eno74-contests`. Repository access: All repositories(새로 만들 저장소라 고를 수 없다). Repository permissions: **Administration: Read and write**(저장소 만들기, Actions 끄기), **Contents: Read and write**(push), Metadata: Read-only(자동). 그 밖의 권한은 주지 않는다. 만료일을 둔다.
3. VM의 podman secret에 들어 있는 자리 표시 값을 토큰으로 바꾸고 컨테이너를 다시 띄운다. ser8의 셸에서 아래 첫 줄을 그대로 실행하고, 아무것도 보이지 않는 채로 토큰을 붙여 넣은 뒤 Enter를 누른다.

```sh
read -rs t && printf %s "$t" | ssh contest-vm sudo -H -u contest env -C / XDG_RUNTIME_DIR=/run/user/1006 podman secret create --replace contest-harness-gh-token - ; unset t
vm podman secret ls                          # 이름과 만든 시각만 나온다
vm systemctl --user restart contest-harness  # 컨테이너는 시작할 때 secret을 읽는다
c gh auth status                             # 토큰이 읽히는지. 자리 표시 값일 때는 실패한다
c gh api orgs/eno74-contests --jq .login     # 조직이 보이는지
```

토큰이 지나는 길: `read -rs`가 화면에 찍지 않고 셸 변수로 받고, 셸 내장 명령 `printf`가 ssh의 표준 입력으로 넘기고, VM에서 `podman secret create … -`가 표준 입력에서 읽는다. 어느 명령의 인자에도, 셸 기록에도, 저장소에도 남지 않는다. `unset t`가 변수를 지운다. VM에서는 contest의 secret 저장소(`~contest/.local/share/containers/storage/secrets/`, contest만 읽는다)에 들어가고 컨테이너 안에서는 환경변수 `GH_TOKEN`이 된다.

토큰을 바꿀 때도 같은 명령이다(`--replace`).

## 4. 설정과 로그인 (소유자)

```sh
c ach config get github_org          # eno74-contests (다르면 c ach config set github_org eno74-contests)
c git config --global user.name '<커밋에 남을 이름>'
c git config --global user.email '<커밋에 남을 메일>'
```

참가 자격(게이트가 읽는다). VM에서 파일을 직접 고친다. `## 참가 자격` 절만 채우고 `## 제출용 개인정보` 절은 비워 둔다. 제출 서식에 들어갈 이름·연락처·서명은 이 파일이 아니라 `/data/owner/`에 둔다([소유자의 제출 정보](#소유자의-제출-정보-the-owners-details)):

```sh
ssh -t contest-vm sudoedit -u contest /home/contest/contest-harness/data/contests/Contest-Harness/data/profile.md
```

모델 로그인(한 번). 로그인 정보는 데이터 볼륨의 `/data/.omp` 아래에만 남는다. 컨테이너에는 브라우저도 열린 포트도 없으므로, 명령이 보여 주는 주소를 자기 브라우저에서 열고 터미널이 요구하는 값을 붙여 넣는다.

```sh
ct omp login anthropic
c omp usage                # 로그인됐는지
c ach doctor               # 실패 0건. 경고 schedule은 정상
```

이 로그인은 이 컨테이너의 에이전트가 쓰고, 에이전트가 읽을 수 있다. API 키를 환경변수로 주는 방식은 쓰지 않는다.

## 5. 처음에는 게이트까지만

`auto_launch`가 `false`인 동안에는 어떤 실행도 공모전 세션을 띄우지 않는다. 로그인한 뒤 첫 정기 실행을 기다리지 않고 손으로 한 번 돌려 본다.

모델 없이 수집만(공고 사이트로 나가는 요청만 생긴다):

```sh
c ach tick
c ach list --state discovered | head -20
```

정기 실행 한 번을 손으로(모델을 쓴다: 1차 거름, 게이트 최대 `gate_batch`건, 보드):

```sh
vm systemctl --user start contest-harness-autorun.service   # 끝날 때까지 기다린다(기다리지 않으려면 --no-block)
vm journalctl --user -u contest-harness-autorun -n 20 --no-pager
c sh -c 'tail -n 40 "$(ls -t $ACH_HOME/data/logs/autorun-*.log | head -1)"'
c ach list --state gate_pass
c cat /data/contests/Contest-Harness/BOARD.md
c ach capacity
```

게이트 판정(`c ach show <id>`)을 몇 건 직접 읽어 본다. 판정이 믿을 만하지 않으면 타이머를 멈춘다(`vm systemctl --user disable --now contest-harness-autorun.timer`).

여기까지는 저장소도 세션도 만들지 않는다. 공모전을 실제로 돌리는 것(`ach route`, `ach launch`, 나중에 `auto_launch`)은 게이트 판정을 몇 회차 본 뒤 소유자가 정한다. 메인 세션은 `ct ach chat`으로 연다.

## 운영

- 로그: 컨테이너는 `vm journalctl --user -u contest-harness`, 정기 실행은 `-u contest-harness-autorun`과 `data/logs/autorun-*.log`, 공모전 세션은 `c ach peek <id>`.
- 다시 배포: `deploy/podman/deploy.sh contest-harness`. 컨테이너가 다시 뜨면 그 안의 headless 세션은 끝난다. 돌던 공모전은 `c ach reconcile`에 `missing`으로 보이고 `ach recover`로 같은 대화를 다시 연다. 직전 이미지로는 `deploy/podman/deploy.sh contest-harness --rollback`. 빌드는 VM의 메모리를 컨테이너와 나눠 쓰므로 세션이 도는 동안에는 배포하지 않는다.
- 컨테이너만 다시 띄울 때는 `vm systemctl --user restart contest-harness`를 쓴다. `podman restart`는 egress 규칙을 넣는 단계를 건너뛴다(다음 정기 실행이 다시 넣고, VM의 uid 규칙은 그대로 걸려 있다).
- 포크·omp·베이스 이미지 올리기: `Containerfile`의 `ACH_COMMIT`, `OMP_VERSION`과 두 아키텍처의 `OMP_SHA256_*`, 이미지 digest를 바꾸고 배포한다. 체크아웃은 시작할 때마다 이미지의 것으로 덮이고 `data/`의 설정·레지스트리·프로필과 보드는 남는다. 포크가 설정 키를 바꿨으면 `c ach doctor`가 알린다.
- VM의 업데이트: 스스로 한다. 본 것은 `ssh contest-vm 'tail -n 20 /var/log/unattended-upgrades/unattended-upgrades.log; uptime -s'`. 자동 재시작을 끄려면 `apt-upgrades.conf`의 `Automatic-Reboot`를 `"false"`로 바꾸고 0·1단계를 다시 한다(그러면 커널 업데이트는 손으로 재시작해야 적용된다).
- `setup.sh`나 `contest-egress.nft`를 고쳤을 때: 0단계의 두 줄로 VM에 다시 보내고 1단계를 다시 돌린다. 달라진 것만 바꾼다.
- 타이머 멈추기: `vm systemctl --user disable --now contest-harness-autorun.timer`.

## 문서와 최종 제출본 (documents)

소유자는 서명까지 들어간 최종 PDF만 보고, 승인하고, 직접 접수한다. 그러려면 컨테이너가 한글 서식을 스스로 PDF로 바꾸고, 쪽을 그려 보고, 개인 항목과 서명을 넣을 수 있어야 한다. 포크는 고치지 않는다. 이미지에 도구를 넣고, 세션이 따를 순서를 `local-rules.md`로 준다.

### 이미지에 든 것

| 무엇 | 어떻게 |
|---|---|
| HWP·HWPX | [rhwp](https://github.com/edwardkim/rhwp) 0.9.1(MIT, Rust). 읽기, 표·누름틀 조사, 칸 채우기, 저장, PDF로 그리기를 한다. 프로젝트의 릴리스 바이너리를 아키텍처마다 SHA-256으로 고정해 받는다(`Containerfile`의 `RHWP_VERSION`, `RHWP_SHA256_ARM64`, `RHWP_SHA256_AMD64`. 값은 릴리스의 `SHA256SUMS.txt`). omp를 넣는 방식과 같다. 소스에서 빌드하지 않는 이유는 아래 비교에 있다. 이미지의 `RHWP_WEBFONT_OFFLINE=1`로 깔린 글꼴만 쓴다(아래 "웹폰트") |
| 그 밖의 형식 | LibreOffice를 화면 없이: Debian의 `libreoffice-writer-nogui`·`-calc-nogui`·`-impress-nogui`. DOCX, ODT, PPTX, XLSX를 PDF로 바꾼다. rhwp가 읽지 않는 형식 때문에 남겼다. Java와 H2Orestart는 넣지 않았다 |
| 글꼴 | `fonts-noto-cjk`(Noto Sans·Serif CJK KR), `fonts-nanum`. 한컴·윈도우 글꼴(함초롬바탕, 맑은 고딕, 바탕, 굴림, 한양신명조 등)은 넣지 않았다(Debian에 없고, 따로 받아 넣으려면 글꼴마다 사용 조건을 확인해야 한다). rhwp는 깔린 글꼴에서 대신할 것을 스스로 고르고(명조 계열은 Noto Serif CJK KR), LibreOffice에는 `fonts-korean.conf`가 그 이름들을 같은 계열의 Noto 글꼴로 바꿔 준다. 글자 모양은 한글에서 연 것과 다르다 |
| `doc-to-pdf` | HWP·HWPX·HML은 `rhwp export-pdf`, 나머지는 `soffice --headless --convert-to pdf`. 잠금(`/tmp/doc-to-pdf.lock`)으로 한 번에 하나만 돌고, 파일마다 300초(`DOC_TO_PDF_SECONDS`)가 지나면 끝낸다(종료 코드 124). 변환기가 0으로 끝나도 제 임시 디렉터리에 PDF가 생겼을 때만 성공으로 친다. LibreOffice의 프로필은 `/tmp`에 두어 컨테이너가 다시 뜨면 사라진다 |
| 쪽 그리기 | `pdftoppm -r 100 -png`(poppler-utils). 에이전트가 그림을 읽어 쪽마다 검수한다 |
| `formfill` | `fill`: HWP·HWPX 사본에 값을 넣는다. 에이전트가 쓴 단계(표의 칸 `set_cell`, 누름틀 `fill_fields`, 글 바꾸기 `replace_text`, 체크박스 `set_checkbox`)에서 `"field": "<항목>"`을 소유자 파일의 값으로 바꿔 rhwp의 계획서(`rhwp run`)로 넘긴다. 모든 단계가 되거나 아무것도 쓰이지 않고, 저장한 파일을 다시 읽어 대조한다. 계획서는 값이 들어 있으므로 `/tmp`(메모리)의 600 파일이고 rhwp가 읽은 뒤 지운다. `unpack`·`pack`: DOCX·ODT처럼 rhwp가 고치지 않는 zip 형식을 풀고 다시 묶으며 XML 안의 `{{항목}}`을 값으로 바꾼다. `stamp`: PDF의 쪽 위 상자에 글자와 그림(서명, 도장)을 얹는다(pypdf, reportlab). `fields`: 항목 이름과 채워졌는지만 보인다. 값은 파일에서 사본으로 바로 가고, 에이전트가 치는 명령의 인자나 도구의 출력에 나오지 않는다 |

메모리: 컨테이너 전체의 4500MB 안에서 돈다. 변환은 한 번에 하나다. 시험 컨테이너의 최고 사용량은 [확인한 것](#확인한-것)에 있다.

### rhwp와 LibreOffice + H2Orestart

처음에는 LibreOffice에 HWP 가져오기 확장 H2Orestart(0.8.1, Java)를 넣었다. 소유자의 제안으로 rhwp와 견주었고(2026-12-11, VM에서), HWP·HWPX는 rhwp로 바꿨다. 견준 문서는 rhwp 저장소의 표본 가운데 한글이 만든 PDF가 함께 있는 정부 문서 셋과, 하네스가 받아 둔 실제 공모전 신청서 하나다. rhwp의 수치는 배포한 설정(웹폰트 끔)의 것이다.

| 무엇 | rhwp 0.9.1 | LibreOffice 26.8 + H2Orestart 0.8.1 |
|---|---|---|
| 지자체 보고서 양식(HWPX, 한글 PDF 30쪽) | 30쪽, 4.0초 | 29쪽, 19.0초 |
| 별표: 보건소 분장사무(HWP, 한글 PDF 4쪽) | 4쪽, 1.4초. 첫 쪽에 34항까지(한글과 같다) | 4쪽, 2.6초. 줄 간격이 좁아 첫 쪽에 44항까지 들어가고 표가 다르게 나뉜다 |
| 국립국어원 업무계획(HWP, 한글 PDF 35쪽) | 35쪽, 30.9초 | 35쪽, 10.9초 |
| 글꼴 | 명조 계열은 Noto Serif CJK KR, 고딕 계열은 Noto Sans CJK KR | 없는 글꼴은 모두 나눔고딕 |
| 실제 공모전 신청서(HWPX, 2쪽) | 2쪽. 표와 글이 제자리. 문서에 든 사설 영역 문자(U+F001) 하나가 빈 네모로 그려진다 | 2쪽. 제목 두 줄이 조금 겹친다. 그 문자는 그리지 않는다 |
| 값 넣기 | 표의 칸을 행·열로(`set_cell`), 누름틀, 체크박스, 글 바꾸기. 계획서 하나로 원자 실행하고 다시 읽어 대조한다. HWP도 HWPX도 제 형식으로 저장한다 | 없다. HWPX의 XML을 손으로 고쳐야 하고 옛 HWP는 고칠 수 없다 |
| 서명 그림을 파일 안에 | `edit insert-image`가 떠 있는 그림으로 넣는다. 그 파일을 다시 그리면 2쪽 서식이 3쪽이 된다(표가 다음 쪽으로 밀린다). 쓰지 않는다 | 없다 |
| DOCX·PPTX·XLSX | 읽지 않는다 | 읽는다 |
| VM에서 빌드 | 되지 않는다. `cargo install rhwp --version 0.9.1 --locked --bin rhwp --features native-skia`(rust 1.93.1, 메모리 한도 4500MB)는 20분 52초 만에 마지막 크레이트를 컴파일하던 rustc가 메모리 한도에서 죽었다(커널의 OOM 기록). `codegen-units=16`으로 그 크레이트만 다시 해도 3분 10초 만에 같았다. Skia는 미리 빌드된 것을 받는다 | Debian 패키지 |
| 크기 | 릴리스 바이너리 69MB(압축 31MB) | LibreOffice 셋과 Java, 확장 |
| 이미지(arm64) | 1.27GB(rhwp + LibreOffice) | 1.41GB(LibreOffice + H2Orestart + Java). 문서 도구를 넣기 전에는 621MB였다 |
| 메모리(시험 컨테이너의 최고) | 486MB(다섯 문서를 rhwp로) | 599MB(여섯 문서를 LibreOffice로) |

그래서: HWP·HWPX는 rhwp가 그리고 채운다. 쪽 나눔이 한글과 같았고, 값을 XML을 건드리지 않고 넣을 수 있다. 소스 빌드는 이 VM에서 되지 않으므로 릴리스 바이너리를 SHA-256으로 고정한다(빌드를 믿는 것은 omp와 같다). LibreOffice는 DOCX 등 때문에 남기고 H2Orestart와 Java는 뺐다. 서명은 어느 쪽으로도 파일 안에 제대로 넣지 못하므로 PDF에 얹는다(`formfill stamp`).

웹폰트: rhwp는 문서가 이름 붙인 글꼴이 깔려 있지 않으면 제 목록의 웹폰트를 변환 도중에 `cdn.jsdelivr.net`에서 받아 PDF에 넣는다(함초롬바탕·함초롬돋움, Noto Sans KR 등. 시험에서 `/data/.cache/rhwp`에 75MB가 쌓였다). 받은 글꼴 가운데 해시가 고정된 것은 KoPub뿐이다. 이 배포는 그것을 끈다(이미지의 환경변수 `RHWP_WEBFONT_OFFLINE=1`): 변환이 네트워크에 기대지 않고, 소유자가 낼 PDF에 그때그때 받은 제삼자의 파일이 들어가지 않는다. 치르는 값은 글자 모양이다(함초롬바탕 대신 Noto Serif CJK KR). 쪽수는 끈 채로도 한글과 같았다. 켜려면 `Containerfile`의 그 줄을 지우고 배포한다.

알고 쓰는 것: rhwp는 0.9대의 빠르게 바뀌는 프로젝트다. 한글의 기호 글꼴 문자(사설 영역)는 그리지 못한다(`local-rules.md`가 사본에서 지우거나 바꾸라고 한다). 한글 자체가 여기에 없으므로 "한글과 같다"는 것은 표본의 한글 PDF와 쪽수·배치를 견준 것이다. 저장한 HWP·HWPX를 한글에서 열어 본 적은 없다. 견준 문서는 넷이다.

### 세션이 하는 순서 (`local-rules.md`)

포크의 문서는 승인 **뒤**에 개인 항목을 넣는다(`ach profile show --for`, `ach readiness --personalized`). 이 배포는 승인 **전**에 넣는다(소유자의 결정, 2026-12-11). 소유자가 승인하는 것이 곧 접수할 파일이 된다.

1. 결과물이 그 밖의 점에서 최종일 때, 개인 항목이나 서명이 들어가는 서식을 공모전 폴더의 `.private/approved/`에 사본으로 만든다. 원본은 덮어쓰지 않는다. `.private/`는 `ach route`가 쓰는 `.gitignore`에 있어 커밋되지 않는다.
2. HWP·HWPX는 `rhwp export-tables`로 칸의 자리를 찾고 `formfill fill`로 넣는다(값은 `"field"`로 가리킨다) → `doc-to-pdf`. DOCX·ODT는 `formfill unpack` → XML의 칸에 `{{이름}}` 같은 자리표시 → `formfill pack`. PDF뿐인 서식은 `formfill stamp`로 칸 위에 글자를 얹는다.
3. 서명은 PDF의 서명 칸에 그림으로 얹는다(`formfill stamp`, 쪽 그림에서 잰 상자). HWP·HWPX 파일 안에는 넣지 않는다(위 비교). 그 파일 자체를 내야 하는 공모전이면 서명이 파일 안에 없다는 것을 승인 요청에 적는다.
4. 최종 PDF의 모든 쪽을 다시 그려 본다.
5. 레벨 2 이상은 서명본을 만든 뒤에 마지막 `final` 채점을 받는다. `ach`가 제출 준비 기록의 파일이 최근 `final` 점수의 `artifacts`에 있기를 요구하기 때문이다. Judge가 실제로 낼 파일을 본다. 독립 평가 패킷에는 `.private/`의 파일이 들어가지 않는다(`ach`가 거절한다).
6. 서명본(`.private/approved/<이름>.pdf`)과 손대지 않은 나머지 파일을 일반 `ach readiness`의 `artifacts`로 기록하고 승인을 요청한다. `--personalized`는 쓰지 않는다.
7. 소유자는 대시보드에서 그 PDF들을 본다(내보내기의 `final_files`, 명령의 `fetch_final`). 승인한 뒤 직접 접수한다. 세션은 접수하지 않고, 승인 뒤에는 파일을 바꾸지 않는다.

`delegation.enabled`와 `delegation.allow_personalization`은 `false` 그대로다. 승인은 건마다 소유자가 한다.

개인정보가 가는 곳과 가지 않는 곳:

- 간다: `/data/owner/`(원본), 공모전 폴더의 `.private/approved/`(사본, 쪽 그림, 최종 PDF). 그리고 모델 제공자: 에이전트가 쪽 그림을 읽어 검수하므로 값과 서명이 모델에 보인다. `ach clean`은 제출이 끝난 공모전의 `.private/`를 하네스의 `data/archive/<id>/`로 옮기므로 사본은 거기에 남는다.
- 가지 않게 한 것: git(추적 파일, 커밋 메시지), `SUBMISSION.md`, 체크포인트, 제출 준비 기록(경로와 해시만 남는다), 승인 요청 요약, 내보내기(파일 이름·크기·쪽수·해시만), 명령의 감사 로그(해시만). `formfill`은 값을 인자로 받지도 출력하지도 않는다. 이것은 규칙과 도구의 모양이 정한 것이지 강제가 아니다: 에이전트는 파일을 읽을 수 있으므로, 조종되면 어디에든 쓸 수 있다([막지 못하는 것](#막지-못하는-것)).

### 소유자의 제출 정보 (the owner's details)

| 파일 (VM) | 컨테이너 안 | 내용 |
|---|---|---|
| `/home/contest/contest-harness/data/owner/submission.md` | `/data/owner/submission.md` | `- 항목: 값` 줄. 프로필의 `## 제출용 개인정보`와 같은 항목(이름, 영문 이름, 한자 이름, 생년월일, 휴대전화, 이메일, 학교·학과)에 주소 등 서식이 묻는 것을 같은 꼴로 더한다 |
| `/home/contest/contest-harness/data/owner/signature.png` | `/data/owner/signature.png` | 서명. 투명 배경의 PNG가 좋다(투명이 없는 스캔은 `formfill`이 흰 바탕을 지운다). 도장이 있으면 `seal.png` |

디렉터리는 700, 파일은 600, 모두 contest의 것이다. 컨테이너가 시작할 때 디렉터리와(없으면) 빈 서식 `submission.md`만 만들고, 있는 파일은 읽지도 바꾸지도 않는다. 포크의 승인 관문(`ach profile show --for`) 밖에 있다: 승인 전에 읽어야 하기 때문이다.

소유자가 쓰는 법. 값이 명령의 인자, 셸 기록, 대화를 지나지 않는다: 글은 VM의 편집기에서 치고, 그림은 표준 입력으로 간다. ser8의 저장소 루트에서:

```sh
deploy/podman/contest-harness/owner-details.sh edit                  # submission.md를 VM의 편집기로 연다
deploy/podman/contest-harness/owner-details.sh signature <서명.png>  # signature.png로 올린다(도장은 seal <파일>)
deploy/podman/contest-harness/owner-details.sh status                # 권한, 크기, 채워진 항목 이름. 값은 나오지 않는다
```

스크립트 없이 같은 일:

```sh
ssh -t contest-vm sudoedit -u contest /home/contest/contest-harness/data/owner/submission.md
ssh contest-vm "sudo -u contest sh -c 'umask 077 && cat > /home/contest/contest-harness/data/owner/signature.png'" < <서명.png>
ssh contest-vm "sudo -u contest sh -c 'chmod 700 /home/contest/contest-harness/data/owner && chmod 600 /home/contest/contest-harness/data/owner/*'"
```

`sudoedit`은 관리자 로그인(VM의 root와 같다)의 임시 사본을 고친 뒤 contest로 써 넣는다. 서명 파일 이름은 인자에 보이지만 내용은 아니다. 지우려면 `ssh contest-vm sudo -u contest rm /home/contest/contest-harness/data/owner/signature.png`. 그러면 세션은 서명을 넣지 못하고 `needs_user_input`으로 멈춘다. 이미 만들어진 사본(`.private/approved/`, `data/archive/`)은 따로 지운다.

### 규칙을 고칠 때

`deploy/podman/contest-harness/local-rules.md`를 고치고 배포한다. 컨테이너가 시작할 때마다 이미지의 것이 `data/local-rules.md`를 덮는다. 볼륨에서 고친 것은 다음 시작 때 사라진다. rhwp를 올릴 때는 `RHWP_VERSION`과 두 아키텍처의 `RHWP_SHA256_*`을 릴리스의 `SHA256SUMS.txt`에서 함께 바꾸고, `test-documents.sh`의 판 번호도 바꾼다. 문서 도구는 `test-documents.sh <이미지>`로 시험한다([확인한 것](#확인한-것)).

## 대시보드 내보내기 (dashboard export)

ser8의 대시보드(다른 저장소, ser8의 계정 `dashboard`)가 몇 분마다 VM에 ssh로 들어와 하네스 상태를 읽어 간다. VM에서 ser8으로 가는 길은 여전히 없다. 방향은 ser8 → VM의 ssh 하나이고, 대시보드는 표준 출력의 JSON만 읽는다.

```sh
ssh -i <대시보드의 키> contest-export@<VM의 주소>     # 명령을 붙여도 무시된다
```

### 무엇이 실행되는가

| 무엇 | 어떻게 |
|---|---|
| 계정 | VM의 `contest-export`(시스템 계정, 암호 없음). 홈 `/var/lib/contest-export`와 `.ssh/authorized_keys`는 root의 것이라 이 계정이 키를 더하지 못한다. sshd가 키의 명령을 계정의 셸로 실행하므로 셸은 `/bin/sh`다 |
| 키 | `authorized_keys`에 한 줄: `restrict,command="/usr/local/bin/contest-export" <키>`. `restrict`가 포트 포워딩, 에이전트·X11 포워딩, 터미널, `~/.ssh/rc`를 막고, `command=`가 클라이언트가 보낸 명령 대신 내보내기 프로그램을 실행한다 |
| 프로그램 | `/usr/local/bin/contest-export`(root의 파일, Python). 인자와 환경(`SSH_ORIGINAL_COMMAND` 포함)을 쓰지 않는다. contest가 아니면 `sudo -n -u contest /usr/local/bin/contest-export`로 자기 자신을 다시 실행한다 |
| sudoers | `/etc/sudoers.d/contest-export`: `contest-export`는 contest로 이 프로그램을 인자 없이 실행할 수 있다. 그 밖의 명령, 다른 계정으로는 안 된다 |
| contest로 하는 일 | `podman exec contest-harness`로: `ach list --json`(레지스트리), `ach board --json`(`BOARD.md`를 레지스트리에서 다시 쓰고 경로를 알려 준다. 정기 실행이 매번 하는 일이다), `head -c 1048576 <그 경로>`(보드의 "사용자 확인 필요" 표), `routed`·`running`·`plan_review`·`awaiting_approval`·`hold`인 항목(많아야 40건)의 공모전 폴더를 한 번에 읽는 `python3 -I -c <프로그램에 든 읽기 코드> /data/contests <[[id, 폴더 이름], …]>`(15초까지. 세션의 마지막 답), 그리고 `awaiting_approval`인 항목마다 `ach approval-status <id> --json`(승인이 묶이는 토큰, 승인할 수 있는지와 승인됐는지, 제출 준비 기록의 파일)과, 그 기록에 PDF가 있으면 `python3 -I -c <프로그램에 든 도우미>`(그 PDF들의 크기와 쪽수. 경로와 해시는 표준 입력의 JSON으로 간다). 그 전에 VM 자체를 읽는다(`host`): `/proc/uptime`·`/proc/stat`·`/proc/meminfo`·`/`의 statvfs와 `podman ps --all --filter name=^contest-harness$ --format json`(10초까지) |

컨테이너가 내놓는 것은 모두 조종된 에이전트가 썼을 수 있다고 본다(레지스트리와 보드는 `/data`의 파일이다).

- 받은 것은 어떤 셸도 거치지 않는다. 명령은 고정된 인자 목록이고, 보드 경로는 `/…/BOARD.md` 꼴(영문·숫자·`._-/`)일 때만 `head`의 인자가 된다.
- 한 명령에서 16MB까지만 읽고, 전체 55초(ssh 쪽에서 60초) 안에 끝나지 않으면 죽이고 `timeout`으로 답한다. 한 번에 하나만 돈다(겹치면 `busy`). [대시보드 명령](#대시보드-명령-dashboard-command)과도 같은 잠금을 써서, 명령이 도는 동안의 내보내기도 `busy`다.
- 출력의 필드는 아래 계약의 것뿐이고 하나씩 이름으로 꺼내 검사한다. 레지스트리의 다른 필드(이력의 메모, 폴더, 저장소, 세션, 제출 기록, 승인 원문, 게이트의 나머지)는 옮기지 않는다. `data/profile.md`, 토큰, 모델 로그인은 읽지 않는다. 명령의 표준 오류는 버린다.
- 조종된 에이전트는 계약의 필드 값(제목, 판정 근거 문장 등)을 바꿀 수는 있다. 대시보드는 이 값을 믿을 수 없는 글로 다뤄야 한다(HTML로 넣지 않는다, `url`은 `http(s)://`로 시작하는 것만 나온다).
- `ach approval-status`는 `awaiting_approval`인 항목에만, 맨 마지막에, 많아야 20건에 부른다. 부를 때마다 결과물 해시를 다시 계산하고 공모전 폴더와 git 이력을 훑기 때문이다. 남은 시간 안에 답이 오지 않으면 거기서 그만두고 문서는 그대로 나간다: 묻지 못했거나 답을 읽지 못한 항목은 `"request_token":""`, `"approval_eligible":false`다. 그 밖의 항목의 막힘 코드와 다음 조치는 보드의 표에 있고, 그것이 `attention`으로 나온다.
- `host`는 컨테이너가 아니라 VM이 읽은 값이라 에이전트가 바꿀 수 없다. 대시보드의 서버 상태 화면이 VM 카드(온라인 여부, CPU·메모리·디스크, 켜진 시간, 컨테이너 상태, 마지막 수신)로 보인다. 컨테이너가 죽었거나 하네스가 답하지 않을 때 더 필요하므로 오류 문서에도 붙는다(contest까지 갔을 때만: `sudo_failed`·`not_installed`·`internal`에는 없다). `podman ps`의 나머지 필드(라벨, 명령줄, 마운트)는 옮기지 않는다.

### 계약 (표준 출력, UTF-8 JSON 한 줄, version 1)

```
{"version":1,"generated_at":"<RFC 3339>",
 "counts":{"<상태>":n, ...},
 "entries":[{"id":"[a-z0-9-]+","title":str,"organizer":str,"url":str,"deadline":RFC 3339|null,
   "state":"discovered|gate_pass|rejected|hold|routed|running|plan_review|awaiting_approval|submitted|followup_pending|closed|skipped|duplicate",
   "type":str|null,"level":1-5|null,"priority":number|null,
   "questions":[str],"reasons":[str],
   "latest_score":{"stage":str,"total":number,"target":number,"verdict":str}|null,
   "updated_at":RFC 3339|null,
   "request_token":str,"approval_eligible":bool,"approved":bool,         ← 이 줄과 다음 줄은 state가 awaiting_approval인 항목에만 있다
   "final_files":[{"name":str,"sha256":"<16진수 64자>","size":바이트|null,"pages":n|null}],
   "last_reply":{"run_id":"[0-9a-f]{64}","at":RFC 3339,"text":str,"answered_request_id":uuid}}],   ← routed·running·plan_review·awaiting_approval·hold이고 답이 있을 때만. answered_request_id는 있을 때만
 "attention":[{"id":str,"code":str,"next":str}],
 "host":{"uptime":초|null,
   "cpu":{"cores":n,"total":jiffies,"idle":jiffies,"load":[1분,5분,15분]}|null,
   "memory":{"total":바이트,"available":바이트,"swap_total":바이트,"swap_free":바이트}|null,
   "disk":{"total":바이트,"free":바이트,"available":바이트}|null,
   "container":{"state":"running|exited|…|not-found|unknown","health":"healthy|unhealthy|starting|","started_at":유닉스 초|null}|null}}
```

- 종료 코드 0이면 위 문서다. 실패하면 종료 코드 1과 `{"version":1,"error":"<코드>","host":{…}}`(`host`는 contest까지 갔을 때만): `busy`(다른 내보내기가 도는 중), `container_unavailable`(컨테이너가 떠 있지 않다), `timeout`, `list_failed`·`board_failed`(`ach`가 실패), `list_invalid`·`board_invalid`(읽을 수 없는 출력), `too_large`, `sudo_failed`, `not_installed`, `internal`. ssh 자체가 실패하면(연결, 키) 표준 출력이 비고 종료 코드는 255다.
- `host`: VM 자체. 읽지 못한 부분은 `null`. `cpu`는 부팅 뒤 모든 코어의 누적 jiffies(`idle`은 iowait 포함, `total`은 user~steal)와 온라인 코어 수·부하라, 사용률은 대시보드가 두 번의 받기 사이 차이로 낸다. `disk`는 `/`의 전체·빈 공간·사용자가 쓸 수 있는 빈 공간. `container`는 `podman ps`의 상태(소문자, 모양이 다르면 `unknown`, 없으면 `not-found`), `Status`의 `(healthy)`류, 마지막 시작 시각이고, podman이 답하지 않으면 `null`.
- `counts`: 13개 상태가 모두 있고(0 포함), 레지스트리 전체를 센다. `entries`에서 빠진 항목도 센다.
- `entries`: `ach list`의 순서(마감 순). `id`가 `[a-z0-9-]{1,100}`이 아니거나 `state`가 위 13개가 아닌 항목은 버리고 세지도 않는다.
- 문자열: 300자에서 자르고, 제어·서식(방향 덮어쓰기, 폭 없는 문자)·사설 영역 문자와 줄 구분자를 지운다(탭과 줄바꿈은 공백). 문자열이 아니면 `""`. `type`, `stage`, `verdict`는 32자.
- `url`: `http://`·`https://`로 시작하고 300자 이하이며 공백·제어 문자가 없을 때만 그대로, 아니면 `""`(자른 주소는 다른 주소다).
- 시각(`deadline`, `updated_at`, `generated_at`): 초와 오프셋이 있는 RFC 3339(`2026-11-02T23:59:00+09:00`). 하네스는 초 없이 저장하므로 `:00`을 붙이고, `24:00`은 하네스처럼 `23:59`로 읽는다. 읽을 수 없으면 `null`. `updated_at`은 이력의 마지막 시각, 없으면 발견 시각.
- `level`: 정수 1~5, 아니면 `null`. `priority`: 유한한 수(절댓값 10억 이하), 아니면 `null`.
- `questions`: `hold` 항목의 게이트 질문, 최대 3개. 다른 상태에서는 `[]`. `reasons`: 게이트 판정 근거, 최대 5개.
- `latest_score`: 점수 이력의 마지막 기록. `total`·`target`이 수가 아니거나 `stage`가 없으면 `null`.
- `attention`: 보드의 "사용자 확인 필요" 표에서, `entries`의 `id`와 맞는 줄만(최대 500줄). `code`는 막힘 코드를 `, `로 이은 것(예: `readiness_missing, needs_user_input`. 없으면 `none`), `next`는 다음 조치 코드(예: `user_submit_approval`, `user_plan_review`, `user_input`, `inspect_runtime`). 코드는 `[a-z0-9_:]`만 받는다.
- `request_token`, `approval_eligible`: `awaiting_approval`인 항목에만 있다(다른 항목에는 키가 없다). `request_token`은 `ach approval-status`의 값으로, 작업 판·제출 준비 기록·점수·규칙 기준 가운데 하나라도 바뀌면 달라진다(`[A-Za-z0-9._:-]{1,128}`, 읽지 못하면 `""`). 대시보드는 승인 요청에 이 값을 `expected_request`로 돌려보낸다. `approval_eligible`은 소유자가 지금 승인할 수 있는지다: 토큰이 있고 `ach approval-status`의 `reasons`에 `delegation_not_granted` 말고는 아무것도 없을 때 `true`. 그 명령의 `eligible`은 위임 승인의 자격이라 위임을 꺼 둔 이 배포에서는 늘 `false`이고, 그래서 쓰지 않는다.
- `approved`: `awaiting_approval`인 항목에만 있다. 지금 요청(`request_token`)에 대한 유효한 제출 승인이 기록돼 있으면 `true`(`ach approval-status`의 `submit_approval_valid`). 승인 뒤에도 접수가 기록되기 전까지 상태는 `awaiting_approval`이다.
- `final_files`: `awaiting_approval`인 항목에만 있다. 소유자가 승인 전에 보고 승인 뒤에 접수할 최종 파일, 곧 지금 제출 준비 기록의 `artifacts` 가운데 이름이 `.pdf`로 끝나는 것(최대 20개. 없으면 `[]`). 이름과 수치뿐이고 내용은 없다. `name`은 경로의 마지막 부분을 문자열 규칙대로 정리한 것(200자 이하. 넘으면 그 파일은 빠진다)이고 두 파일의 이름이 같을 수 있다. 파일을 가리키는 것은 `sha256`(기록된 해시)이고, [명령](#대시보드-명령-dashboard-command)의 `fetch_final`에 이 값을 보낸다. `size`: 컨테이너 안에서 다시 읽어, 공모전 폴더 안의 일반 파일이고 해시가 기록과 같으며 `%PDF-`로 시작할 때의 바이트 수. 없거나 바뀌었거나 PDF가 아니면 `null`. 15MB(15,728,640바이트)를 넘는 파일은 읽지 않고 크기만 낸다. `pages`: `pdfinfo`가 센 쪽수, 모르거나 받을 수 없는 파일이면 `null`. `size`가 15,728,640 이하의 수인 파일만 `fetch_final`로 받을 수 있다. PDF가 아닌 제출 파일(HWPX, 영상 등)은 여기 나오지 않는다. 이 값들은 컨테이너가 낸 것이라 믿을 수 없는 글로 다룬다. `fetch_final`은 VM이 해시를 다시 계산한 파일만 내준다.
- `last_reply`: 공모전 세션의 마지막 답. 세션(`ach launch`와 [대시보드 명령](#대시보드-명령-dashboard-command)이 띄운 `omp -p`)은 `<폴더>/.harness/session.log`에 이어 쓴다. 실행마다 처음에 `Working...` 한 줄을 쓰고, 끝날 때 마지막 메시지를 한꺼번에 쓴다. 그래서 파일 끝 1MB에서 마지막 `Working...` 줄 뒤의 글(32KB까지)이 가장 최근 실행의 마지막 답이다. 그 실행이 아직 돌고 있으면 비어 있고, 그러면 키가 없다. 그 줄이 없으면 읽은 부분 전체다. 실행이 끝난 뒤 같은 파일에 붙은 오류(`Error: …`, `[Stopped by SIGTERM]`)도 그 실행의 글에 들어간다.
  - `text`: 터미널 이스케이프, 제어·서식·사설 영역 문자를 지우고(줄바꿈과 탭은 남긴다) 앞뒤 빈 줄을 뺀 것. 3,500자(코드 포인트)를 넘으면 그 안의 마지막 줄 끝에서 자르고 다음 줄에 `…(대시보드에서 전체 보기)`를 붙인다(합해서 3,500자 이하). 깨진 UTF-8은 U+FFFD가 된다. 조종된 에이전트가 쓴 글이므로 대시보드는 믿을 수 없는 글로 다룬다(멘션, 링크, 마크다운).
  - `run_id`: `sha256("<id>\n<그 실행이 session.log에서 시작하는 바이트 위치>\n<읽은 글>")`의 16진수. 같은 실행은 내보낼 때마다 같은 값이고, 새 실행이 끝나면 바뀐다. 끝난 실행 뒤에 오류가 붙어도 바뀐다.
  - `at`: `session.log`의 수정 시각. `answered_request_id`: `.private/user-replies.jsonl`(대시보드 명령이 사용자의 답을 적는 곳)의 마지막 줄의 `request_id`(UUID v4일 때만). 답의 글은 옮기지 않는다.
  - 폴더를 읽는 코드는 컨테이너 안에서 돌고, 폴더 이름(`[A-Za-z0-9][A-Za-z0-9._-]*`)만 인자로 받으며, `/data/contests` 바로 아래 디렉터리가 아니면 건너뛴다. 실패하거나 15초 안에 끝나지 않으면 문서는 `last_reply` 없이 나간다.
- 크기: 1,000,000바이트 이하. 넘으면 먼저 `last_reply`를 `at`이 오래된 것부터 빼고, 그래도 넘으면 항목을 오래된 것부터 뺀다. 먼저 30일 넘게 바뀌지 않은 `discovered`·`skipped`·`duplicate`·`closed`, 다음에 그 네 상태의 나머지, `rejected`, 그 밖의 상태, 마지막에 `awaiting_approval`·`plan_review`·`hold`·`running`. 빠진 수는 `counts`의 합과 `entries`의 길이의 차다. 285건에서 0.11MB였다.

### 키 넣기, 바꾸기, 없애기

키는 ser8의 `dashboard` 계정이 만들고 개인 키는 그 계정에만 둔다(**소유자**, 대시보드 저장소의 절차). 공개 키 한 줄만 여기로 온다. 공개 키는 비밀이 아니지만 저장소에는 넣지 않는다.

```sh
# 소유자, ser8에서 dashboard로: 암호 없는 전용 키
sudo -u dashboard ssh-keygen -t ed25519 -N '' -C dashboard-contest-export -f /home/dashboard/.ssh/contest-export
sudo cat /home/dashboard/.ssh/contest-export.pub        # 이 한 줄을 eno74에게

# eno74, ser8의 저장소 루트에서: 공개 키를 VM에 보내고 넣는다
git archive HEAD deploy/podman/contest-harness | ssh contest-vm 'rm -rf contest-harness-setup && mkdir contest-harness-setup && tar -x -C contest-harness-setup --strip-components=3'
ssh contest-vm 'cat > contest-harness-setup/export.pub' < <공개 키 파일>
ssh contest-vm sudo bash contest-harness-setup/setup.sh --dry-run --export-key contest-harness-setup/export.pub
ssh contest-vm sudo bash contest-harness-setup/setup.sh --export-key contest-harness-setup/export.pub
```

- `--export-key`는 VM의 파일이나 키 한 줄(인자 하나)을 받는다. `<종류> <base64> [주석]`만 받아들이고, 앞에 옵션이 붙은 줄, 개인 키, 두 줄 이상은 거절한다. `authorized_keys`는 언제나 이 한 줄로 바뀐다. 키는 하나뿐이다.
- **바꾸기**: 새 공개 키로 같은 명령을 다시 실행한다. 옛 키는 그 순간부터 통하지 않는다.
- **없애기**: `ssh contest-vm sudo bash contest-harness-setup/setup.sh --no-export-key`. `authorized_keys`를 지운다. 계정과 프로그램은 남지만 들어올 키가 없다. 급하면 `ssh contest-vm sudo rm /var/lib/contest-export/.ssh/authorized_keys`도 같다.
- 옵션 없이 `setup.sh`를 돌리면 있는 키를 그대로 둔다.
- 대시보드 쪽(소유자): VM의 호스트 키를 `dashboard`의 `known_hosts`에 넣는다(`ssh contest-vm cat /etc/ssh/ssh_host_ed25519_key.pub`의 출력 앞에 VM의 주소를 붙인 한 줄). `ssh -o BatchMode=yes -o IdentitiesOnly=yes -i <키> contest-export@<주소>`.

확인(키를 가진 쪽에서):

```sh
ssh -i <키> contest-export@<주소> | head -c 100           # {"version":1,"generated_at":...
ssh -i <키> contest-export@<주소> id | head -c 100        # 같은 문서. id는 실행되지 않는다
ssh -i <키> -tt contest-export@<주소>                     # PTY allocation request failed 뒤에 문서
ssh -i <키> -N -L 18022:127.0.0.1:22 contest-export@<주소>  # 연결하면 open failed: administratively prohibited
```

이 키가 새도 할 수 있는 일은 이 문서를 받는 것뿐이다. VM의 보안 목록이 ser8의 주소에서 오는 22번만 받으므로, 그것도 ser8에서만 된다. 프로그램을 고쳤을 때는 0단계의 두 줄로 다시 보내고 `setup.sh`를 돌린다(키는 그대로다).

## 대시보드 명령 (dashboard command)

내보내기가 읽는 길이고, 이것이 쓰는 길이다. 소유자가 대시보드에서 한 일(Discord 스레드의 "답하기" 버튼과 입력 창, 대시보드 화면의 버튼)을 ser8의 대시보드가 VM에 ssh로 보낸다. 요청 JSON 하나가 표준 입력으로 가고 응답 JSON 하나가 표준 출력으로 온다. 방향은 여전히 ser8 → VM의 ssh뿐이다. 소유자의 글은 공모전 세션으로만 간다: 이 길 위에서 그 글을 읽고 답을 지어내는 모델은 없다.

```sh
ssh -T -i <대시보드의 명령 키> contest-command@<VM의 주소> < request.json     # 명령을 붙여도 무시된다
```

### 계약 v1 (규범)

아래는 계약의 원문이고, 대시보드 쪽 호출자와 VM 쪽 프로그램이 함께 따르는 기준이다. 바꿀 때는 여기와 프로그램과 호출자를 함께 바꾼다. 원문이 정하지 않았거나 나중에 덧붙은 줄이 앞 줄을 고친 곳을 VM 쪽이 어떻게 채웠는지는 그 아래 [VM 쪽이 계약을 채운 방식](#vm-쪽이-계약을-채운-방식)에 있다.

**Contest command channel — contract v1 (ser8 dashboard → Oracle VM)**

Transport: `ssh -i /home/dashboard/.ssh/contest-command -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=/home/dashboard/.ssh/contest-export.known_hosts contest-command@<vm>`; the request JSON is written to stdin (≤ 16 KiB, UTF-8); the VM side is a forced command, SSH_ORIGINAL_COMMAND ignored. Timeout 90 s. One request per connection.

Request:
```
{"version":1,
 "request_id":"<uuid v4>",            // idempotency key; a repeated id returns the stored result, never re-executes
 "id":"[a-z0-9-]+",                   // contest id
 "action":"answer|choose_concept|approve_plan|approve_submit|skip|launch|gate|stop|stop_all|resume_all|fetch_final",
 "text":"<owner's literal words, ≤4000 chars>",   // required for answer, approve_plan, approve_submit, skip; optional otherwise
 "concept":1|2|3,                      // choose_concept only
 "expected_request":"<request_token>", // approve_submit only; must equal current ach approval-status request_token
 "sha256":"<64 lowercase hex>",        // fetch_final only; the final file's sha256 from the export's final_files
 "by":"discord:<user id>|dashboard:<email>"}
```
Response (stdout, also on failure; exit 0 when ok, 1 otherwise):
```
{"version":1,"request_id":"...","ok":true|false,"code":"<stable code>","message":"<fixed Korean sentence chosen by the VM script, never model/page text>","state":"<contest state after>"|null,
 "file":{"name":"<file name>.pdf","sha256":"<64 hex>","size":bytes,"pages":n|null,"content_base64":"<the PDF>"}}   // only in an ok response to fetch_final
```
Codes: ok, duplicate, bad_request, unknown_id, wrong_state, stale_request (token mismatch), busy, capacity, harness_error, timeout.

Action semantics (VM side):
- answer: deliver the owner's text to the contest session as a quoted user reply (stored under the contest folder `.private/user-replies.jsonl` with request_id, time, by). If the session is not running and the state is running/plan_review/awaiting_approval, reopen it with `ach restart <id>` (same conversation) and a fixed launch message telling it to read the new reply. Never interpreted as an approval.
- choose_concept: same as answer with a fixed text "사용자가 콘셉트 N번을 골랐다".
- approve_plan: only in plan_review; `ach approve <id> --note-file <file with the owner's text>`.
- approve_submit: only in awaiting_approval and only if `ach approval-status` is eligible and its request_token == expected_request; `ach approve <id> --note-file ...` (never --delegated). Then notify the session the same way as answer (fixed text).
- skip: `ach transition <id> skipped --note-file ...` from discovered/gate_pass/hold/routed only.
- launch: only gate_pass/routed; `ach route` if needed then `ach launch` (capacity enforced by ach; no --force).
The export (contract v1) gains, for awaiting_approval entries only, "request_token" (string) and "approval_eligible" (bool); additive, version stays 1.
- gate (added 12-04, owner: gates run only on the owner's button): run one harness gate round on demand — `ach tick` (collect) + ContestGate for at most N=4 discovered entries nearest the deadline that are not already past due, as the scheduled automation would, but only when invoked; refuse with code `capacity` when `omp usage` shows the 5-hour window ≥ 70 % used. `id` is "all" for this action. Long-running: start it detached and return `ok` immediately; progress shows up in the export.
- launch also refuses with `capacity` when the 5-hour window ≥ 70 % used.
- 12-04 finding: headless sessions cannot be resumed in the same conversation (`omp --restore requires an interactive terminal`), so `ach restart` fails for runner omp + workspace headless. For answer/choose_concept/approve_* notifications, start a NEW headless run in the contest folder with a fixed prompt: read CONTEST.md, the last checkpoint, docs and `.private/user-replies.jsonl`, then continue from the checkpoint. (Or switch the workspace to tmux.)
- stop (added 12-05, owner): stop the contest's running session (kill its process group via the recorded handle; state stays as is, a later answer/launch starts a new run). `id` = contest id.
- stop_all (added 12-05, owner's emergency stop): `id` = "all". Set new_work_frozen true, stop every contest session and any running gate round. Always allowed (no capacity check).
- resume_all: `id` = "all". Set new_work_frozen false (does not start anything by itself).
- Final files (added 12-11, item 66: the owner reads the final, signed PDFs, approves, and sends them himself). The contest session fills the personal fields and places the signature BEFORE it asks for the submit approval (from the owner's files on the VM, `/data/owner/submission.md` and `/data/owner/signature.png`, outside the fork's profile gate), and records those signed PDFs as the artifacts of the normal readiness record (not `--personalized`). So what the owner approves is what is sent.
  - The export (contract v1) gains, for awaiting_approval entries only: "approved" (bool: a valid submit approval is recorded for the current request) and "final_files": `[{"name","sha256","size","pages"}]`, the PDFs among the current readiness record's artifacts (at most 20; names only, no content). `name` is the file's name (cleaned text ending in `.pdf`, ≤ 200 chars; two files may share a name, the sha256 tells them apart), `sha256` the recorded hash, `size` the bytes of the file when it is still the recorded file (null when it is missing, changed, or no PDF; for a file over 15 MB its size, unverified), `pages` the page count (null when unknown or the file cannot be fetched). A file can be fetched when `size` is a number ≤ 15,728,640. Additive, version stays 1.
  - fetch_final: `id` = contest id, `sha256` = one `final_files[].sha256`. Only in awaiting_approval (before the owner's approval and after it), only a file the current readiness record lists whose name ends in `.pdf`, at most 15 MB (15 × 1024 × 1024 bytes). The VM reads the file, hashes it again outside the container and answers `ok` with `file` only when the bytes have that sha256 and start with `%PDF-`. `content_base64` is standard base64 (≤ 20,971,520 chars; the whole response ≤ ~21 MB, so read stdout without the usual small cap for this action). Refusals: `wrong_state` (not awaiting_approval; or the file is larger than 15 MB), `stale_request` (the hash is not in the current record, or the file no longer matches it: refresh the export and ask again), `unknown_id`. Read-only: nothing is recorded in the harness, no session is started, no approval is implied. `text` is not needed.
  - A repeated `request_id` of a fetch_final never returns the file again: `duplicate` with `ok: false`. Fetch again with a new `request_id`. (`file` is present exactly when `code` is `ok`.)
  - The PDF is produced inside the container by an agent that may be steered: treat `name` as untrusted text and the bytes as an untrusted PDF (post it as an attachment; do not render it server-side with anything that executes content).
  - approve_submit is unchanged. After it, the session is started with a fixed text as before; that text now also says the final files are the ones already recorded, are not to be changed or personalised again, and that the owner sends them.

### 무엇이 실행되는가

내보내기와 같은 꼴이고, 계정과 키는 따로다. 내보내기 키로는 명령을 보낼 수 없고 명령 키로는 내보내기를 읽을 수 없다.

| 무엇 | 어떻게 |
|---|---|
| 계정 | VM의 `contest-command`(시스템 계정, 암호 없음, 셸 `/bin/sh`). 홈 `/var/lib/contest-command`와 `.ssh/authorized_keys`는 root의 것이라 이 계정이 키를 더하지 못한다 |
| 키 | `authorized_keys`에 한 줄: `restrict,command="/usr/local/bin/contest-command" <키>` |
| 프로그램 | `/usr/local/bin/contest-command`(root의 파일, Python). 인자와 환경(`SSH_ORIGINAL_COMMAND` 포함)을 쓰지 않는다. 두 번 돈다. `contest-command`로는 표준 입력에서 16 KiB까지(10초 안에) 읽고, 모든 필드를 검사하고, 통과한 요청만 `sudo -n -u contest /usr/local/bin/contest-command`의 표준 입력으로 넘기고, 감사 로그에 한 줄을 쓴다. `contest`로는 잠금을 잡고, `request_id`를 찾아보고, 행동 하나를 `podman exec contest-harness`로 수행한다 |
| sudoers | `/etc/sudoers.d/contest-command`: `contest-command`는 contest로 이 프로그램을 인자 없이 실행할 수 있다. 그 밖의 명령(내보내기 프로그램 포함), 다른 계정으로는 안 된다 |
| 잠금 | 내보내기와 같은 파일(`/run/user/1006/contest-export.lock`). 명령끼리도, 명령과 내보내기도 겹치지 않는다. 기다리지 않고 `busy`로 답한다. `busy`는 결과로 남기지 않으므로 같은 `request_id`로 다시 보내면 된다 |
| 결과 | `/var/lib/contest-command/state/results.json`(contest의 것, 컨테이너의 볼륨 밖). 마지막 1000건의 `request_id`와 요청의 해시와 응답. 수행하기 전에 "받았다"를 먼저 적고, 끝나면 응답을 적는다. `fetch_final`이 내준 파일은 적지 않는다(코드와 메시지만) |
| 감사 로그 | `/var/log/contest-command/audit.log`. 디렉터리는 root의 것이고 파일은 `contest-command:adm` 640이다: contest가 되기 전의 계정이 쓰므로, 컨테이너를 돌리는 contest는 이 파일을 고치지 못한다. 요청마다 JSON 한 줄: `at`, `request_id`, `id`, `action`, `by`, `file`(`fetch_final`이 청한 파일의 SHA-256, 다른 행동에서는 `null`), `ok`, `code`, `detail`(걸린 단계의 코드. 예: `bad_text`, `frozen`, `approve_failed`, `first_ok`), `state`, `ms`. 소유자의 글과 파일의 내용은 적지 않고, 검사에서 떨어진 필드는 `null`이다. 이 파일을 열 수 없으면 아무것도 수행하지 않는다(`harness_error`). `logrotate`가 달마다 돌리고 12개를 남긴다 |
| 컨테이너 안에서 | `ach`와 `omp usage`는 고정된 인자 목록으로 부른다. 파일과 프로세스를 다루는 일(답 붙이기, 세션 띄우기·찾기·끝내기, 게이트 회차)은 프로그램에 들어 있는 도우미를 `python3 -I -c <소스>`로 돌리고 지시를 JSON으로 표준 입력에 준다. VM 쪽 프로그램은 볼륨 아래의 경로를 스스로 열지 않으므로, 거기 심어 둔 링크는 컨테이너 밖으로 이어지지 않는다 |

컨테이너는 조종됐다고 보고, 요청은 소유자의 권한이라고 본다.

- **인자가 되는 것은 정규식을 통과한 값뿐이다.** 공모전 id(`[a-z0-9-]{1,100}`), `request_id`(소문자 UUID v4), `by`(`discord:<숫자>` 또는 `dashboard:<메일 주소>`). 소유자의 글은 어떤 셸도 인자도 거치지 않는다: `ach`에는 표준 입력으로 가고(`--note-file /dev/stdin`. 볼륨의 파일을 거치지 않으니 `ach`가 읽기 전에 바꿔치기할 틈이 없다), 세션에는 공모전 폴더의 `.private/user-replies.jsonl`로 간다.
- **검사.** UTF-8 JSON 객체 하나, 16 KiB 이하, 같은 키 두 번 금지, 계약에 없는 키 금지. `version`은 정수 1, `action`은 열한 가지 가운데 하나, `id`는 위의 꼴(`gate`·`stop_all`·`resume_all`은 `"all"`만). `text`는 4000자 이하이고 탭·줄바꿈 말고는 제어 문자가, 그리고 짝 없는 서로게이트가 없어야 하며, 필요한 행동에서는 공백뿐이면 안 된다. `concept`은 `choose_concept`에만, 정수 1~3. `expected_request`는 `approve_submit`에만, `[A-Za-z0-9._:-]{1,128}`. `sha256`은 `fetch_final`에만, 소문자 16진수 64자. 하나라도 어긋나면 `bad_request`이고 메시지 끝에 걸린 곳이 붙는다(`size`, `json`, `fields`, `version`, `request_id`, `action`, `id`, `by`, `text`, `concept`, `expected_request`, `sha256`).
- **컨테이너가 내놓는 것**은 크기를 재고(목록 16MB, `fetch_final`의 파일 15MB와 그것을 base64로 실은 답, 그 밖 64KB) JSON으로 읽어 이름으로 꺼낸다. 표준 오류는 버린다. 응답의 `message`는 프로그램에 적힌 문장 가운데 하나이고 `state`는 13개 상태 가운데 하나이거나 `null`이다.
- **밖으로 나가는 파일은 한 가지다.** `fetch_final`이 내주는 PDF 하나. 어느 파일인지는 컨테이너의 제출 준비 기록이 정하지만(경로는 인자가 아니라 도우미의 표준 입력으로 간다), 도우미가 공모전 폴더 안의 일반 파일인지 보고, VM 쪽 프로그램이 받은 바이트의 SHA-256을 컨테이너 밖에서 다시 계산해 요청의 값과 같고 `%PDF-`로 시작할 때만 내보낸다. 조종된 에이전트는 기록을 고쳐 다른 PDF를 올릴 수는 있다: 그 파일은 소유자가 보는 목록에 그 해시로 나타난다. 내용이 무엇인지는 이 채널이 보증하지 않는다. 대시보드는 받은 것을 믿을 수 없는 PDF로 다룬다.
- **넘지 않는 선.** 승인에 `--delegated`를, 실행에 `--force`를 붙이지 않는다. 설정을 바꾸는 행동은 `stop_all`과 `resume_all`뿐이고 바꾸는 키는 `new_work_frozen` 하나다. `delegation`과 그 밖의 설정은 어떤 행동도 건드리지 않는다.
- **시간.** 요청 하나의 모든 명령이 80초(ssh 쪽에서 86초, 호출자는 90초) 안에 끝나지 않으면 `timeout`이다. 컨테이너 안의 명령도 `timeout`으로 감싸 같이 끝낸다. 중간에 끊긴 요청의 `request_id`는 다시 수행되지 않으므로(아래), 상태를 본 뒤 새 `request_id`로 보낸다.
- 여기서 띄운 세션과 게이트 회차는 정기 실행처럼 `oom_score_adj` 500으로 돈다.

### VM 쪽이 계약을 채운 방식

| 행동 | 받는 상태 | 하는 일 |
|---|---|---|
| `answer` | `running`, `plan_review`, `awaiting_approval` | `.private/user-replies.jsonl`에 `{"request_id","at","by","action":"answer","text"}` 한 줄을 붙이고, 세션이 돌고 있지 않으면 새 실행을 띄운다. 다른 상태는 `wrong_state`다(읽을 세션이 없는 답을 말없이 쌓아 두지 않는다) |
| `choose_concept` | 같다 | 같다. `text`는 고정 문장 `사용자가 콘셉트 N번을 골랐다`, 그리고 `"concept":N`. 요청에 `text`가 있으면 `note`로 붙는다 |
| `approve_plan` | `plan_review` | `ach approve <id> --note-file /dev/stdin --by <by>`. 상태가 `running`이 된 것을 확인한 뒤, 고정 문장과 소유자의 글(`note`)을 한 줄로 붙이고 새 실행을 띄운다 |
| `approve_submit` | `awaiting_approval` | `ach approval-status`의 토큰이 `expected_request`와 다르면 `stale_request`, 막힘이 있으면 `wrong_state`. 아니면 `ach approve <id> --note-file /dev/stdin --by <by>`, 그리고 다시 `ach approval-status`: 토큰이 그대로이고 `submit_approval_valid`여야 `ok`다. 그 뒤 `approve_plan`처럼 세션에 알린다 |
| `skip` | `discovered`, `gate_pass`, `hold`, `routed` | `ach transition <id> skipped --note-file /dev/stdin --by <by>` |
| `launch` | `gate_pass`, `routed`, 그리고 도는 세션이 없는 `running` | 동결 중이면 `wrong_state`, 5시간 사용량이 70% 이상이면 `capacity`. `gate_pass`·`routed`: `ach capacity`에서 그 레벨의 빈자리가 0이면 `capacity`, 아니면 (`gate_pass`일 때 `ach route <id>` 뒤) `ach launch <id>`. `running`: 새 실행을 띄운다. 세션이 돌고 있으면 `wrong_state` |
| `gate` | (`id`는 `"all"`) | 동결 중이면 `wrong_state`, 5시간 사용량이 70% 이상이면 `capacity`, 회차가 이미 돌고 있으면 `wrong_state`. 아니면 회차를 떼어 띄우고 바로 `ok` |
| `stop` | 어느 상태든 | 그 공모전의 세션을 끝낸다. 도는 것이 없어도 `ok`다(메시지가 다르다). 상태는 그대로다 |
| `stop_all` | (`"all"`) | `ach config set new_work_frozen true`를 먼저 하고, 모든 공모전 세션과 게이트 회차를 끝낸다 |
| `resume_all` | (`"all"`) | `ach config set new_work_frozen false`. 아무것도 띄우지 않는다 |
| `fetch_final` | `awaiting_approval`(승인 전에도, 뒤에도) | `ach approval-status`의 제출 준비 기록에서 `sha256`이 같고 이름이 `.pdf`로 끝나는 파일을 찾는다. 없으면 `stale_request`. 도우미가 그 파일을 읽어 오고(15MB 초과면 `wrong_state`, 폴더 밖·링크·없는 파일이면 `stale_request`), VM 쪽에서 해시와 `%PDF-`를 다시 본 뒤(다르면 `stale_request`) 응답의 `file`로 내준다. 하네스에는 아무것도 기록하지 않고 세션도 띄우지 않는다. 다른 상태는 `wrong_state` |

- **메모.** `ach`가 기록하는 메모는 소유자의 글 그대로이고, 그 아래에 한 줄이 붙는다: `(contest-command: by <by>, request <request_id>, at <시각>)`. `--by`는 요청의 `by`다. 승인 기록과 이력에 누가 언제 보냈는지가 남는다.
- **새 실행.** 계약의 12-04 줄대로 `ach restart`를 쓰지 않는다. `ach launch`가 만드는 것과 같은 명령을 컨테이너 안에서 새 세션으로 띄운다: `ACH_SESSION=<id>`와 함께 `omp --cwd <폴더> -p [--config .harness/omp-preset.yml | --model <model_by_level>] <runner_args.omp> @.harness/launch-prompt.md "<고정 문장>"`. 프리셋은 실행 때 쓴 파일이 남아 있을 때만, 지시문은 있을 때만 붙는다. 고정 문장은 이것이 새 실행이고 이전 대화가 이어지지 않음을 알리고, `CONTEST.md`, 마지막 체크포인트(`ach checkpoint <id>`), `docs/`와 산출물, `.private/user-replies.jsonl`을 읽고 체크포인트에서 이어 가라고 하며, 사용자의 말은 인용으로만 다루고 승인은 `ach`에 기록된 것만 유효하다고, 멈추기 전에 답 파일에 새 줄이 있는지 다시 보라고 한다. 들어가는 값은 id와 `request_id`뿐이다. 출력은 `ach launch`의 세션처럼 `.harness/session.log`에 붙으므로 `ach peek`으로 보인다. 띄운 프로세스는 `.private/command-session.json`에 적어 둔다(`ach`의 레지스트리에는 적을 길이 없어 `ach reconcile`은 이 실행을 보지 못하고 `missing`이라고 한다). 러너가 `omp`, 작업 환경이 `headless`일 때만 한다(아니면 `harness_error`).
- **세션이 도는지.** `ach`가 기록한 handle(`pid:<pid>/<시작 시각>:…`)과 `.private/command-session.json`의 프로세스 그룹이 살아 있고 그 pid의 시작 시각이 기록과 같은지, 또는 `ACH_SESSION=<id>`를 환경에 가진 프로세스가 있는지로 본다. `stop`은 그 그룹들과 그 프로세스들에 SIGTERM을 보내고, 5초 뒤에도 남은 것에 SIGKILL을 보낸다. 시작 시각이 다른 pid(다시 쓰인 번호)와 pid 1은 건드리지 않는다. 모두 컨테이너 안에서 컨테이너의 사용자로 한다.
- **게이트 회차.** 컨테이너 안에서 `flock -n -o /tmp/contest-harness-autorun.lock timeout -k 60 3h …`로 떼어 돈다. 정기 실행(`contest-harness-autorun.service`)과 같은 잠금이라 둘이 겹치지 않는다. 차례: `ach tick --json`(수집) → `ach list --state discovered --json`에서 마감이 지나지 않은 항목을 마감이 가까운 순으로(마감 없는 것은 맨 뒤) 4건까지 고름 → 그 id만 적은 고정 지시문으로 `omp -p` 한 번(항목 하나에 `ContestGate` 하나. 지시문은 포크의 `automation.md`에서 가져온 글 다루는 규칙과 게이트 단계만이고, 수집·실행·승인·정리·설정 변경을 하지 말라고 한다) → `ach board --json`. 고르는 것은 모델이 아니라 도우미다. 로그는 `data/logs/gate-<시각>.log`. 결과는 내보내기의 `counts`와 항목 상태로 보인다.
- **`stop_all`이 끝내는 것.** `ACH_SESSION`을 환경에 가진 모든 프로세스, 기록된 세션의 프로세스 그룹, 이 채널이 띄운 게이트 회차(`CONTEST_COMMAND_ROUND`), `ach autorun`과 그 아래의 프로세스. 컨테이너의 첫 프로세스와 손으로 `podman exec`한 다른 것(예: `ach chat`)은 그대로다.
- **승인할 수 있는지.** `approve_submit`과 내보내기의 `approval_eligible`은 같은 기준이다: `ach approval-status`의 `reasons`에 `delegation_not_granted` 말고는 없을 것. 그 명령의 `eligible`은 위임 승인의 자격이라 위임을 꺼 둔 이 배포에서는 늘 `false`다. `ach approve`가 쓰기 직전에 제 조건을 다시 검사한다.
- **같은 `request_id`.** 수행은 한 번이다. 다시 오면 `code`는 `duplicate`, `ok`와 `state`는 처음 결과의 것, `message`는 "이미 처리한 요청입니다. 처음 결과: <처음 메시지>"다. 같은 `request_id`인데 요청 내용이 다르면 `duplicate`에 `ok: false`다. 처음 요청이 끝나기 전에 끊겼어도(결과를 적지 못함) 다시 수행하지 않고 `duplicate`에 `ok: false`로 답한다. `bad_request`와 `busy`는 남기지 않는다. `fetch_final`은 다르다: 파일을 남겨 두지 않으므로 같은 `request_id`가 다시 오면 처음이 성공했어도 `duplicate`에 `ok: false`이고 `file`이 없다. 다시 받으려면 새 `request_id`로 보낸다. `file`은 `code`가 `ok`일 때만 있다.
- **`state`.** 행동 뒤의 상태다. `"all"` 행동, `bad_request`, `busy`, `unknown_id`, 그리고 어디까지 갔는지 모르는 실패(`timeout`, 대부분의 `harness_error`)에서는 `null`이다.
- **표준 오류의 한 줄.** 명령 없이 ssh를 부르면 클라이언트가 터미널을 청하고 `Pseudo-terminal will not be allocated…`를 찍는다. `-T`를 주면 찍지 않는다.

### 한계

- **도는 세션에 보낸 답.** headless 세션에는 말을 넣을 길이 없다. 세션이 돌고 있으면 답은 파일에 붙기만 하고, 그 세션이 파일을 볼 때 읽힌다. 이 채널이 띄운 실행은 멈추기 전에 다시 보라는 말을 들었지만, `ach launch`로 뜬 첫 실행은 그 파일을 모른다. 그 실행이 끝난 뒤 `launch`(또는 답을 한 번 더)로 새 실행을 띄우면 읽는다.
- **`approve_submit`의 틈.** `ach approve`는 사용자 승인에 기대 토큰을 받지 않는다(위임 승인에만 받는다). 그래서 앞뒤로 토큰을 본다. 사이에 바뀌었으면 `stale_request`로 답하고 기록된 승인을 확인하라고 알린다. 이 확인이 잡는 것은 승인하려는 사이 세션이 새 점수나 준비 기록을 남긴 경우다. 조종된 에이전트는 레지스트리를 직접 고칠 수 있고([막지 못하는 것](#막지-못하는-것)), 그것은 이 채널이 막지 못한다.
- **`stop`, `stop_all`.** 프로세스 그룹과 환경의 표지로 찾는다. 표지를 지우고 세션을 떠난 프로세스는 찾지 못한다. 컨테이너 안을 남김없이 끝내려면 `vm systemctl --user restart contest-harness`다.
- **`--score-ok`로 들어온 승인 대기.** `ach approval-status`가 점수 이유를 내므로 `approval_eligible`이 `false`이고 이 채널로 승인되지 않는다. 터미널에서 `ach approve`로 한다.
- **이 키가 새면.** 할 수 있는 일은 계약의 열한 가지이고, 거기에는 승인(사용자 승인으로 기록된다)과 실행, 그리고 승인 대기 중인 공모전의 최종 PDF 받기(소유자의 이름·연락처·서명이 들어 있다)가 들어 있다. 내보내기 키보다 무거운 키다. ser8의 `dashboard` 계정에만 두고, 의심되면 바로 `--no-command-key`로 지운다. VM의 보안 목록이 ser8의 주소에서 오는 22번만 받으므로 ser8 밖에서는 쓰지 못한다.

### 키 넣기, 바꾸기, 없애기 (명령)

내보내기 키와 같은 절차이고 옵션 이름만 다르다. 두 키는 서로 다른 파일에 있고, 한 옵션은 제 파일만 바꾼다.

```sh
# 소유자, ser8에서 dashboard로: 암호 없는 전용 키
sudo -u dashboard ssh-keygen -t ed25519 -N '' -C dashboard-contest-command -f /home/dashboard/.ssh/contest-command
sudo cat /home/dashboard/.ssh/contest-command.pub        # 이 한 줄을 eno74에게

# eno74, ser8의 저장소 루트에서: 공개 키를 VM에 보내고 넣는다
git archive HEAD deploy/podman/contest-harness | ssh contest-vm 'rm -rf contest-harness-setup && mkdir contest-harness-setup && tar -x -C contest-harness-setup --strip-components=3'
ssh contest-vm 'cat > contest-harness-setup/command.pub' < <공개 키 파일>
ssh contest-vm sudo bash contest-harness-setup/setup.sh --dry-run --command-key contest-harness-setup/command.pub
ssh contest-vm sudo bash contest-harness-setup/setup.sh --command-key contest-harness-setup/command.pub
```

- **바꾸기**: 새 공개 키로 같은 명령. **없애기**: `ssh contest-vm sudo bash contest-harness-setup/setup.sh --no-command-key`(급하면 `ssh contest-vm sudo rm /var/lib/contest-command/.ssh/authorized_keys`). 옵션 없이 돌리면 있는 키를 그대로 둔다.
- 대시보드 쪽(소유자): 호스트 키는 내보내기에 쓰는 `known_hosts` 파일을 같이 쓴다(계약의 Transport 줄).

확인(키를 가진 쪽에서):

```sh
ssh -T -i <키> contest-command@<주소> < /dev/null          # {"version":1,"request_id":null,"ok":false,"code":"bad_request",...
ssh -T -i <키> contest-command@<주소> id < /dev/null       # 같은 응답. id는 실행되지 않는다
printf '%s' '{"version":1,"request_id":"<새 uuid v4>","id":"no-such-id","action":"stop","by":"discord:1"}' | ssh -T -i <키> contest-command@<주소>   # "code":"unknown_id"
ssh contest-vm sudo tail -n 3 /var/log/contest-command/audit.log
```

프로그램을 고쳤을 때는 0단계의 두 줄로 다시 보내고 `setup.sh`를 돌린다(키, 결과, 감사 로그는 그대로다).

## 이전 완료

공모전 작업은 Oracle VM의 contest-harness가 맡는다. ser8의 contest-runner는 영구 종료했고 서비스 유닛, 타이머, 환경 파일을 삭제했다.

## 되돌리기

```sh
vm systemctl --user disable --now contest-harness-autorun.timer
vm systemctl --user stop contest-harness-autorun.service contest-harness.service
vm sh -c 'rm -f ~/.config/containers/systemd/contest-harness.container ~/.config/containers/systemd/contest-harness-egress.nft ~/.config/systemd/user/contest-harness-autorun.service ~/.config/systemd/user/contest-harness-autorun.timer'
vm systemctl --user daemon-reload
```

소유자: GitHub에서 토큰을 폐기하고, 모델 제공자 쪽에서 이 로그인을 끊는다. VM에 남는 것은 데이터(`/home/contest/contest-harness/data`)와 secret(`vm podman secret rm contest-harness-gh-token`)이다. 다 없애려면 클라우드 콘솔에서 VM을 지운다. `setup.sh`에는 되돌리는 옵션이 없다.

대시보드가 더 들어오지 못하게만 하려면 두 키를 지운다: `ssh contest-vm sudo bash contest-harness-setup/setup.sh --no-export-key --no-command-key`.

## 확인한 것

VM에서 본 것이다(2026-12-04, Ubuntu 24.04 arm64, podman 4.9.3). ser8에서는 이미지를 빌드하지 않았고 컨테이너도 띄우지 않았으며 root로 실행한 것이 없다.

| 무엇 | 본 것 |
|---|---|
| `setup.sh` | `--dry-run`: 바꿀 것 15건을 보여 주고 아무것도 바꾸지 않음. 실제 실행: 15건. 다시 실행: `done: 0 change(s)`. 끝의 시험은 [1](#1-vm-준비-eno74-한-번)의 다섯 줄 그대로. ser8에서 `--dry-run`: 로그인이 있는 `contest` 계정을 보고 멈춤 |
| 빌드 | VM에서 329초(그중 `cargo build --release` 3분 14초), arm64 이미지 621MB. 빌드 중 VM의 사용 메모리는 본 때마다 1.2GB 아래였다 |
| 규칙 전(pasta만, 관리자 로그인의 일회용 컨테이너) | 메타데이터 `/opc/v1/instance/`, `/opc/v2/instance/`, `/opc/v2/identity/cert.pem`: `200`, `200`, `200`. VM의 loopback: `000` |
| 규칙 후(`test-isolation.sh`, 같은 일회용 컨테이너) | 메타데이터, VM의 VCN 주소, 게이트웨이, `10.0.0.1`, `172.16.0.1`, `192.168.0.1`, `100.64.0.1`, `169.254.0.2`, ser8의 tailnet 주소: 모두 `000`. `https://example.com`: `200`. 모든 검사 통과 |
| 돌고 있는 컨테이너(contest, 두 겹 모두) | 메타데이터(`/opc/v1`, `/opc/v2`), `10.0.0.1`, VM 자신의 VCN 주소 `:22`, `100.64.0.1`, `100.100.100.100`, ser8의 tailnet 주소 `:8090`·`:22`, `172.16.0.1`, `192.168.0.1`: 모두 `000`. `https://example.com`, `https://www.wevity.com`, `https://api.github.com`: `200`, `200`, `200` |
| uid 규칙만(네임스페이스의 규칙을 지우고 시험한 뒤 다시 넣음) | 메타데이터, `10.0.0.1`, VM 자신의 VCN 주소, `100.64.0.1`, ser8의 tailnet 주소: 모두 `000`, `https://example.com`: `200`. VM의 규칙 카운터가 20에서 63으로 늘었다 |
| VM에서 contest로 직접(컨테이너 밖) | `127.0.0.1:22`, `0.0.0.0:22`, VM의 VCN 주소 `:22`, `169.254.169.254:80`·`:53`, `127.0.0.53:53`: 모두 막힘. VM의 이름 풀이도 되지 않음. root는 `127.0.0.1:22`와 `169.254.169.254:80`이 열림 |
| 사용자, 권한 | `uid=65532(contest)`, `CapEff`·`CapBnd` 0, `NoNewPrivs: 1`. `podman exec --user 0`도 `CapEff` 0 |
| 한도 | `memory.max=4718592000`, `memory.swap.max=0`, `pids.max=1024`, `cpu.max=100000 100000` |
| 마운트 | `/data` 하나와 읽기 전용 `/`. `/home`은 비어 있고 `/etc/harness`, `/run/podman`, docker 소켓은 없다. 환경변수의 비밀값은 `GH_TOKEN` 하나 |
| VM 재시작 | 손으로 재시작해 봄: 밀려 있던 커널 업데이트가 적용되고, `contest-egress.service`가 contest의 사용자 관리자보다 먼저 뜨고, 컨테이너가 재시도 없이 뜨고, 네임스페이스에 규칙이 있고, 막힌 주소는 그대로 `000`, 타이머가 다음 실행을 잡고 있음. 듣는 포트는 sshd와 loopback의 이름 풀이뿐 |
| 토큰을 넣는 명령 | [3](#3-github-조직과-토큰-소유자)의 명령을 지어낸 값으로 실행: 다시 띄운 컨테이너의 `GH_TOKEN`이 그 값이고 `gh auth status`는 `The token in GH_TOKEN is invalid`. 그 뒤 자리 표시 값으로 되돌렸다 |
| 수집(`ach collect --pages 1`, 모델 없음) | 12곳 가운데 11곳에서 공고를 받음: linkareer 20, detizen 17, campuspick 16, wevity 15, thinkcontest 13, allcon 12, allforyoung 12, kaggle 10, devpost 9, contestkorea 8. dacon만 실패(`window.__NUXT__`를 찾지 못했다): AWS WAF가 `202`와 `x-amzn-waf-action: challenge`로 답한다. ser8에서 같은 요청을 보내도 같은 답이라, VM의 주소를 막은 것이 아니다. 이 VM의 주소를 막은 곳은 없었다 |
| 정기 실행 | 타이머가 켜져 있고 다음 실행이 잡혀 있음. 로그인 전에 손으로 돌리면 규칙을 다시 넣은 뒤 omp가 `No default model selected`로 끝나고 유닛은 종료 코드 1 |
| 하네스 | `ach doctor`: 체크아웃·버전·설정·runner·workspace ok, 저장소는 `eno74-contests`에 만든다(남는 실패는 git 작성자 정보, 4단계. `gh` 줄은 토큰이 있는지만 본다). `ach capacity`: 세션 1개, 워커 1명, 메모리 5.1GB에서 1.5GB를 뺀 예산 3.6GB |
| 대시보드 내보내기 | `setup.sh --export-key`로 시험용 키를 넣고 ser8에서: 명령 없이 0.11MB의 JSON(285건, 모두 `discovered`, `attention` 0건), 1.3초. `id; cat /etc/passwd`나 `$(id >&2); sh -i`를 붙여도 같은 문서. `-tt`: `PTY allocation request failed`. `-L`: `open failed: administratively prohibited`. `-R`: `remote port forwarding failed`. sftp·scp: 문서만 돌아와 실패. 관리자 키로 `contest-export` 로그인: `Permission denied`. 셋을 동시에: 하나는 문서, 둘은 `busy`. `contest-export`로 `sudo -n -u contest id`, 인자를 붙인 실행, `sudo -n id`: 거절. 다시 실행: `done: 0 change(s)`. 그 뒤 `--no-export-key`로 시험용 키를 지웠고 그 키는 `Permission denied`. 지금 VM에는 키가 없다(소유자의 키를 넣기 전) |
| 대시보드 명령 (2026-12-05) | `setup.sh`: `--dry-run`이 바꿀 것 10건, 실행 10건, 다시 실행 `done: 0 change(s)`, 끝의 시험은 [1](#1-vm-준비-eno74-한-번)의 `command` 두 줄. `--command-key`로 시험용 키를 넣고 ser8에서: `id; cat /etc/passwd`나 `$(id >&2); sh -i`를 붙여도 `bad_request` 응답이고, 요청과 함께 `ach config set …`을 붙여도 요청만 처리된다. `-tt`: `PTY allocation request failed`. `-L`: `open failed: administratively prohibited`. `-R`: `remote port forwarding failed`. sftp·scp: 응답만 돌아와 실패. 관리자 키로 `contest-command`, 시험용 키로 `contest-export`·`ubuntu`·`contest`: `Permission denied`. 깨진 JSON, 17 KiB, 없는 행동, 계약에 없는 키(`dry_run`): `bad_request`(0.7초). 없는 id: `unknown_id`. 그리고 시험용 레지스트리 항목 하나(`ach add`, 저장소 없이 라우팅)로 행동마다: **skip** `routed`→`skipped`, 메모에 넣은 `$(touch …)`·백틱·따옴표가 글자 그대로 기록되고 실행되지 않음. 같은 `request_id`를 다시: `duplicate`이고 한 번만 수행됨. 같은 `request_id`로 다른 요청: `duplicate`, `ok: false`. **launch** `routed`→`running`(실제 `ach launch`, 3.9초), 다시 launch는 `wrong_state`. **stop**: omp가 SIGTERM으로 끝남, 다시 stop은 `ok`("돌고 있는 세션이 없습니다"). `running`에서 launch: 새 실행(`ACH_SESSION`, `oom_score_adj` 500). 도는 동안 **answer**: 파일에 붙기만 함. 멈춘 뒤 answer: 새 실행이 10초 안에 `.private/user-replies.jsonl`을 읽고 답이 시킨 파일을 씀(먼저 온 답 안의 `$(id)`는 실행하지 않았고 승인으로 보지 않았다고 스스로 적음). **choose_concept**: 고정 문장과 `concept`, `note`. `plan_review`에서 **approve_plan**: `running`, 승인 기록에 `by`와 원문. `awaiting_approval`에서 내보내기에 `request_token`과 `approval_eligible: true`(그 항목에만. `ach approval-status`의 `eligible`은 `false`, `reasons`는 `delegation_not_granted`). 옛 토큰으로 **approve_submit**: `stale_request`, 승인 기록 없음. 맞는 토큰: `ok`, `submit_approval_valid: true`, 위임 표시 없음. 그 뒤의 answer는 승인을 더하지 않음. 상태가 맞지 않는 행동(`discovered`에서 approve_plan·answer·launch·approve_submit, 건너뛴 뒤의 skip, `plan_review`에서 skip, `running`에서 approve_plan): `wrong_state`. 셋을 동시에: 하나는 `ok`, 둘은 `busy`. 잠금을 쥐고 있는 동안: 내보내기도 명령도 `busy`. 동결 중 **gate**: `wrong_state`. **resume_all** 뒤 gate: 회차가 뜸(`flock … timeout … ach tick --json`), 다시 gate는 `wrong_state`. **stop_all**: 동결되고 회차와 세션이 끝남, 레지스트리는 그대로(수집이 끝나기 전에 멈췄다). 요청 하나에 0.7~2초. 끝난 뒤: 시험 항목(`manual-example-invalid-contest-command-test`)은 `skipped`로 남겼고 그 폴더는 지웠다. 시험용 키는 `--no-command-key`로 지웠고 그 키는 `Permission denied`. 동결은 시험 전처럼 켜져 있다. 지금 VM에는 명령 키가 없다(소유자의 키를 넣기 전) |
| 문서 도구 (2026-12-11) | 빌드: 캐시 없이(`podman build --no-cache`) 643초(그중 `cargo build --release` 3분 23초), arm64 이미지 1.27GB(문서 도구 전 621MB). 그동안 VM의 사용 메모리는 5초마다 재어 가장 높을 때 1,744MB였다(컨테이너가 떠 있는 채로). 캐시가 있는 배포는 전체 161초. 그 이미지로 `test-documents.sh`: `all checks passed`, 일회용 컨테이너의 메모리는 가장 높을 때 471MB(한도 4,500MB). rhwp와 LibreOffice + H2Orestart의 비교는 [문서와 최종 제출본](#문서와-최종-제출본-documents)의 표(같은 날, 같은 VM). rhwp를 소스에서 빌드하는 것(`cargo install rhwp --version 0.9.1 --locked --features native-skia`, 메모리 한도 4,500MB)은 두 번 다 rustc가 메모리 부족으로 죽어 끝나지 않았다(20분 52초, `codegen-units=16`으로 3분 10초). 배포 뒤: `/data/owner`의 두 파일은 수정 시각이 배포 전과 같고(내용은 읽지 않았다), `data/local-rules.md`는 이미지의 것과 같고, `new_work_frozen`은 `false` 그대로, 컨테이너 안에서 `curl`로 `169.254.169.254`·`10.0.0.1`·`127.0.0.1:22`는 `000`, `example.com`은 `200`. `setup.sh`: 바꿀 것 2건(두 프로그램), 다시 실행 0건, 두 `authorized_keys`는 그대로 |
| 최종 파일 (2026-12-11) | 포크(`ach` 0.9.0, 일회용 컨테이너): `.private/approved/x.pdf`를 보통 `ach readiness`로 등록하면 level 1과 2 모두 `awaiting_approval`로 가고 `ach approval-status`의 `reasons`는 `delegation_not_granted`뿐이다. level 2는 그 파일이 가장 최근 `final` 채점의 `artifacts`에 없으면 거절된다. `ach route`가 `.private/`를 `.gitignore`에 넣는다. VM에서 시험용 레지스트리 항목 하나(`ach add`, level 1, 저장소 없이 라우팅)와 지어낸 인적 사항·서명으로: 시험용 HWPX → `formfill fill` 4단계(`read back the same`) → `doc-to-pdf` 1쪽 → `formfill stamp` → `.private/approved/신청서.pdf`(`git check-ignore`가 무시한다고 답함) → `ach readiness` → `awaiting_approval`. 내보내기(0.9초): 그 항목에 `approval_eligible: true`, `approved: false`, `final_files`에 이름·해시·26,303바이트·1쪽. **fetch_final**(0.6초): 응답 35,382바이트, 풀어낸 내용의 SHA-256이 요청한 값과 같고 `%PDF-`로 시작. 같은 `request_id`를 다시: `duplicate`, 파일 없음. 기록에 없는 해시: `stale_request`. `discovered`인 항목: `wrong_state`. 없는 id: `unknown_id`. 대문자 해시, `stop`에 붙인 `sha256`: `bad_request`. 감사 로그의 줄마다 `file`. 세션을 띄우지 않고 `ach approve`로 승인을 기록한 뒤: 내보내기에 `approved: true`, fetch_final은 그대로 `ok`. 끝난 뒤: 시험 항목(`manual-example-invalid-item66-fetch-final-test`)은 `skipped`로 남겼고 그 폴더는 지웠다. 시험은 `/data/owner`를 읽지 않았다(`formfill --owner <시험용 폴더>`) |

일회용 컨테이너 시험을 다시 하려면(VM의 관리자 로그인으로 한다. root도 contest도 쓰지 않고, 유닛 파일에서 플래그를 읽어 일회용 컨테이너를 띄우고 지운다. 이미지 뒤에 주소를 더 적으면 그 주소도 답하지 않는지 본다):

```sh
git archive HEAD | ssh contest-vm 'rm -rf harness-src && mkdir harness-src && tar -x -C harness-src && cd harness-src &&
  podman build -q -f deploy/podman/contest-harness/Containerfile -t localhost/harness-contest-harness:test . &&
  deploy/podman/contest-harness/test-isolation.sh localhost/harness-contest-harness:test
  podman rmi localhost/harness-contest-harness:test; cd .. && rm -rf harness-src'
```

CI(`container` 작업, x86-64 러너)는 버리는 러너에서 `setup.sh`를 실제로 돌린다: `--dry-run`이 아무것도 바꾸지 않는지, 실행 뒤 uid 1006이 `127.0.0.1:22`와 `169.254.169.254:80`에 닿지 못하고 `example.com:443`에는 닿는지, 두 번째 실행이 아무것도 바꾸지 않는지, `contest-export`가 내보내기 말고는 sudo로 실행하지 못하고 컨테이너가 없을 때 `container_unavailable`로 답하는지, `--export-key`가 키 한 줄만 넣고 옵션이 붙은 줄·개인 키·두 줄을 거절하는지. `contest-command`도 같은 식으로: sudo로 제 프로그램만 실행하는지, 컨테이너가 없을 때 검사를 통과한 요청이 `harness_error`로, 같은 `request_id`가 다시 오면 `duplicate`로, 없는 행동이 `bad_request`로 답하고 셋 다 감사 로그에 남는지, `--command-key`가 제 파일만 바꾸는지. 내보내기 문서를 만드는 부분은 `test-export.py`가 시험한다(필드 고르기, 문자열·시각·주소 정리, 보드 표 읽기, 크기 한도, 승인 대기 항목의 토큰). 명령 프로그램은 `test-command.py`가 `podman`·`ach`·`omp`의 대역을 두고 실제로 돌려 시험한다: 요청 검사, 행동마다 `ach`에 가는 인자와 표준 입력, 답 파일과 띄운 실행의 인자·환경, 상태·토큰·사용량·동결에 따른 거절, 세션 끝내기(다시 쓰인 pid는 건드리지 않음), 게이트 회차가 고르는 항목, `request_id`당 한 번, 잠금, 시간 초과, 감사 로그. 그리고 이미지를 빌드해 `test-isolation.sh`를 돌린다. arm64 이미지는 CI가 아니라 VM의 배포가 빌드한다.

문서 도구는 `test-documents.sh`가 같은 CI 작업에서, 빌드한 이미지의 일회용 컨테이너로 시험한다(지어낸 인적 사항과 서명으로): 시작 스크립트가 `/data/owner`와 양식, `local-rules.md`를 놓는지, HWPX·HWP·DOCX·ODT가 PDF가 되고 쪽수가 맞는지, 한글 글꼴 이름이 깔린 글꼴로 바뀌고 rhwp가 글꼴을 받지 않는지, 변환이 한 번에 하나씩 돌고 멈춘 변환이 시간 한도에서 끝나는지, `formfill`이 인적 사항을 사본에 넣고 값을 출력하지 않으며 없는 항목·맞지 않는 계획에서 아무것도 쓰지 않는지, 서명이 PDF의 그 자리에 들어가고 쪽수가 그대로인지, 컨테이너를 다시 시작해도 `/data/owner`에 써 둔 파일이 그대로이고 고친 `local-rules.md`가 이미지의 것으로 돌아오는지. `test-export.py`는 `final_files`와 `approved`를(PDF만, 해시가 다르거나 폴더 밖이거나 너무 큰 파일은 수치 없이), `test-command.py`는 `fetch_final`을(상태, 기록에 없는 해시, 기록된 뒤 바뀐 파일, PDF가 아닌 파일, `request_id`당 한 번) 시험한다.

시험하지 않은 것: 모델 로그인, 실제 토큰으로 하는 `ach route`(명령 채널의 `gate_pass`에서 시작하는 launch도 그래서 대역으로만), 게이트 실행(소유자의 계정이 있어야 한다. 명령 채널의 게이트 회차는 띄운 뒤 수집 중에 멈췄고, 게이트 단계는 소유자가 누를 때 처음 돈다), 5시간 사용량 70%에서의 거절과 `timeout`(대역으로만). 업데이트 뒤의 자동 재시작은 설정이 읽히는 것만 보았다(`apt-config dump`).

문서 쪽에서 시험하지 않은 것: 소유자의 실제 인적 사항과 서명을 실제 양식에 넣는 것(시험은 그 파일들을 읽지 않는다), 세션이 `local-rules.md`의 순서를 실제 공모전에서 따르는지(모델 실행이 있어야 한다), 승인 뒤에 뜨는 세션의 동작, 실제 공모전의 DOCX 양식.
