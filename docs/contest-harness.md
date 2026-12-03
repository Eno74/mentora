# contest-harness: Autocontest-Harness를 격리된 컨테이너로 돌리기 (ser8, `contest` 계정)

[Autocontest-Harness](https://github.com/Eno74/Autocontest-Harness)(Rust CLI `ach`와 omp 에이전트 세션)를 ser8에서 `contest` 계정의 rootless Podman 컨테이너로 돌린다. 포크는 고치지 않고, 정해 둔 커밋(v0.9.0, `e5dc79d`)을 이미지 안에서 빌드한다. 컨테이너 방식은 `docs/containers.md`, 파일은 `deploy/podman/contest-harness/`에 있다.

지금의 `contest-runner`(system 유닛과 타이머, `docs/deploy.md`)를 나중에 대신한다. 이 문서의 배포는 옛 러너를 건드리지 않는다. 둘은 같은 계정에서 나란히 돌 수 있고, 옮기는 것은 소유자가 따로 한다([옛 러너에서 옮기기](#옛-러너에서-옮기기-나중에-소유자)).

- `sudo`가 필요한 단계와 비밀값을 넣는 단계는 소유자가 한다(**소유자**). 나머지는 eno74가 저장소 루트에서 한다(**eno74**).
- 저장소와 이미지에는 토큰, 로그인 정보, API 키가 없다.

## 무엇이 어디서 도는가

| 무엇 | 어디 | 메모 |
|---|---|---|
| 계정 | `contest` (uid 1006) | 서비스들이 도는 `apps`와 따로 둔다. linger가 켜져 있어 부팅하면 컨테이너가 뜬다 |
| 이미지 | `deploy/podman/contest-harness/Containerfile` | 베이스 이미지는 digest, 포크는 커밋, omp는 버전과 SHA-256으로 고정. `ach`, omp, git, gh, tmux. 사용자 `contest`(65532) |
| 컨테이너 | `contest-harness.container` → 사용자 유닛 `contest-harness.service` | 준비만 하고 잠들어 있는 상주 컨테이너. 일은 밖에서 `podman exec`로 시킨다 |
| 정기 실행 | `contest-harness-autorun.timer` → `contest-harness-autorun.service` | 6시간마다(00·06·12·18시) `podman exec contest-harness ach autorun`. 배포는 설치만 하고 켜지 않는다 |
| 데이터 | `/home/contest/contest-harness/data` → 컨테이너의 `/data`(= `$HOME`) | 유일한 마운트. omp 로그인, git·gh 설정, 하네스 체크아웃(`/data/contests/Contest-Harness`, 그 안의 `data/`에 설정·레지스트리·프로필), 공모전 폴더(`/data/contests/<이름>`) |
| GitHub 토큰 | podman secret `contest-harness-gh-token` → 환경변수 `GH_TOKEN` | 전용 조직에만 쓸 수 있는 fine-grained 토큰 |
| egress 규칙 | `contest-harness-egress.nft`(컨테이너의 네트워크 네임스페이스), `deploy/podman/contest-egress.nft`(호스트, uid 1006) | 아래 [격리](#격리) |

### 고른 것과 이유

- **`workspace: "headless"`** (tmux가 아니라). 컨테이너에는 화면을 보는 사람이 없다. headless 세션은 한 번 실행 명령(`omp -p`)이라 일이 끝나면 프로세스가 끝나고, tmux 세션처럼 입력을 기다리며 메모리 한도 안에 남아 있지 않는다. 출력은 공모전 폴더의 `.harness/session.log`에 남고 `ach peek`으로 본다. 세션 안에서 답해야 하는 공모전(콘셉트 카드 선택 등)은 headless로 진행하지 못한다. 그런 공모전을 돌리게 되면 `ach config set workspace tmux`로 바꾼다(tmux는 이미지에 들어 있고, `podman exec -it contest-harness tmux attach -t contest-harness`로 붙는다).
- **정기 실행은 systemd 사용자 타이머** (`schedule.scheduler: "cron"`으로 `ach schedule install`을 하는 대신). 컨테이너에 cron 데몬을 두지 않아도 되고, 일정이 컨테이너 밖에 있어 에이전트가 고칠 수 없으며, 실행 기록이 journald에 남는다. 설정의 `schedule.scheduler`는 `"cron"`으로 적어 두었다(Orca automation을 쓰지 않는다는 뜻). crontab은 설치하지 않으므로 `ach doctor`는 `schedule: cron에 정기 실행이 없다`고 경고한다. 정상이다.
- **상주 컨테이너.** headless 세션은 `ach launch`가 띄운 백그라운드 프로세스라, 실행이 끝나면 사라지는 한 번짜리 컨테이너에서는 살아남지 못한다.

### 설정 템플릿

`deploy/podman/contest-harness/config.json`이 첫 시작 때 `data/config.json`이 된다(이미 있으면 그대로 둔다). 포크의 기본값과 다른 값만 적었다.

| 키 | 값 | 이유 |
|---|---|---|
| `github_org` | `"REPLACE-WITH-CONTEST-ORG"` | 자리 표시. 소유자가 조직을 만든 뒤 바꾼다(4단계). 바꾸기 전에는 `ach route`가 저장소를 만들지 못하고 멈춘다 |
| `runner`, `workspace` | `"omp"`, `"headless"` | 위 |
| `auto_launch` | `false` | 정기 실행이 공모전 세션을 띄우지 않는다. 수집·게이트·보드만 한다 |
| `max_running`, `max_workers` | `1`, `1` | 메모리 6GB 안에서 공모전 하나, 워커 하나 |
| `gate_batch` | `4` | 정기 실행 한 번에 병렬로 게이트하는 수의 상한(포크 기본값 16). 처음에는 작게 |
| `schedule` | `cron: "0 */6 * * *"`, `scheduler: "cron"`, `scout_hours: "0-5"` | 타이머와 같은 시각. 00시 실행만 웹 검색(`ContestScout`)까지 한다. 컨테이너의 시간대는 호스트와 같다 |
| `delegation.enabled` | `false` | 제출 승인을 위임하지 않는다 |

바꿀 때는 `ach config set <키> <값>`을 쓴다(아래 `c` 함수).

## 격리

컨테이너 안의 에이전트는 셸을 쓰고, 모르는 사람이 쓴 웹 페이지와 첨부 파일을 읽는다. 프롬프트 인젝션으로 조종될 수 있다고 보고, 조종되어도 닿을 수 있는 곳을 좁힌다.

| 무엇 | 어떻게 |
|---|---|
| 권한 | rootless Podman, 컨테이너 안에서도 root가 아닌 사용자(65532), `DropCapability=ALL`, `NoNewPrivileges=true`, 읽기 전용 루트 파일 시스템 |
| 자원 | 메모리 6GB(swap 없음), 프로세스·스레드 1024개, CPU 4개. 컨테이너 전체(모든 세션과 그 자식)에 걸린다. 호스트 메모리가 모자라면 서비스보다 먼저 죽는다: 컨테이너가 띄운 것과 정기 실행이 띄운 것은 `oom_score_adj` 500으로 돈다(손으로 `podman exec`한 것은 부른 셸의 값을 물려받는다) |
| 파일 | 마운트는 `/data` 하나. 다른 홈 디렉터리, podman·docker 소켓, 환경 파일은 없다 |
| 네트워크 | 공개 인터넷만. 아래 |
| GitHub | 전용 조직 하나에만 쓸 수 있는 토큰. 소유자의 다른 저장소에는 닿지 않는다 |
| 모델 로그인 | 컨테이너의 데이터 볼륨에만 있다. 호스트의 다른 계정 로그인과 무관하다 |

### egress

pasta만으로는 호스트의 loopback(`127.0.0.1`의 study, vaultwarden 등)에만 닿지 않는다. LAN, 공유기, tailnet 주소로는 나간다. 규칙을 넣기 전의 컨테이너에서 tailnet 주소의 대시보드와 공유기 관리 화면이 200으로 열리는 것을 확인했다. 그래서 두 겹으로 막는다.

1. **컨테이너의 네트워크 네임스페이스 안** (`contest-harness-egress.nft`, root 필요 없음). 유닛이 컨테이너를 띄운 직후 `podman unshare nsenter … nft -f`로 넣는다. 사설 대역(`10/8`, `172.16/12`, `192.168/16`), tailnet 대역(`100.64/10`), link-local(`169.254/16`), 멀티캐스트·브로드캐스트, IPv6의 `fc00::/7`·`fe80::/10`·`ff00::/8`로 가는 패킷을 버린다. 컨테이너 안의 어떤 프로세스도 `CAP_NET_ADMIN`이 없어 이 규칙을 바꾸지 못한다. 규칙을 넣지 못하면 유닛이 실패하고 컨테이너는 내려간다. 정기 실행 유닛은 실행 직전에 규칙을 다시 넣는다(`podman restart`처럼 systemd를 거치지 않고 컨테이너를 다시 띄워 네임스페이스가 새로 생긴 경우에도 규칙이 있게).
2. **호스트, 계정 전체** (`deploy/podman/contest-egress.nft`, root가 설치). `apps-egress.nft`와 같은 방식으로, uid 1006이 사설 대역·tailnet 대역·호스트의 loopback으로 여는 새 연결을 버린다. 컨테이너가 나가는 연결은 호스트에서 pasta의 소켓이고 pasta는 contest로 돌기 때문에, 1의 규칙이 없거나 컨테이너를 벗어난 프로세스에도 걸린다. 예외는 이름 풀이(`127.0.0.53:53`) 하나다.

호스트 자신의 주소(LAN 주소, tailnet 주소)는 모두 막는 대역 안에 있다. 컨테이너 안의 `127.0.0.1`은 컨테이너 자신이다.

이름 풀이는 유닛에 적은 공개 서버(`1.1.1.1`, `9.9.9.9`)로 한다. 호스트의 설정을 물려받으면 검색 도메인으로 tailnet 이름이 들어온다. 같은 이유로 `/etc/hosts`도 호스트 것을 복사하지 않고 이미지의 것을 쓴다(`--no-hosts`).

### 막지 못하는 것

- **공개 인터넷으로 내보내기.** 공개 인터넷은 열려 있으므로, 조종된 에이전트는 컨테이너 안에서 읽을 수 있는 것을 밖으로 보낼 수 있다. 읽을 수 있는 것: GitHub 토큰(`GH_TOKEN`), omp의 모델 로그인 정보, `data/profile.md`, 공모전 폴더. 그래서 토큰은 전용 조직으로 좁히고, 그 조직에는 공모전 저장소만 둔다. `data/profile.md`의 `## 제출용 개인정보` 절은 제출 단계 전까지 비워 둔다(`ach profile show`의 승인 검사는 파일을 직접 읽는 것을 막지 못한다). 모델 로그인은 유출을 의심하면 제공자 쪽에서 세션을 끊는다.
- **디스크.** 데이터 볼륨에는 용량 한도가 없고 호스트의 루트 파일 시스템을 같이 쓴다. 에이전트가 디스크를 채우면 다른 서비스에 영향이 간다. 막으려면 root가 크기를 정한 파일 시스템(loop 이미지나 project quota)을 `/home/contest/contest-harness/data`에 마운트해야 한다. 이 배포에는 들어 있지 않다. 그때까지는 `sudo du -sh /home/contest/contest-harness/data`로 본다.
- **소유자의 공개 주소.** 공개 이름으로 열린 서비스(터널 뒤의 대시보드·study)는 인터넷의 누구에게나 보이는 만큼 컨테이너에서도 보인다. 그 서비스들의 로그인이 막는다.
- **`ach`의 승인 관문.** 포크의 문서대로 안전장치이지 샌드박스가 아니다. 컨테이너 안의 에이전트는 `ach`와 같은 사용자라 `data/`를 직접 고칠 수 있다. 제출 같은 바깥 행동을 막는 것은 위의 격리와, 에이전트가 가진 자격(토큰 하나)뿐이다.
- **옛 러너와 같은 계정.** 옮기기 전까지 옛 `contest-runner`의 프로세스도 uid 1006이라 `/home/contest/contest-harness`를 읽을 수 있다. 옛 러너의 모델은 도구 없이 돈다(README의 contest-runner 절).

## 0. 미리 보기 (eno74)

```sh
git switch main && git pull
bash deploy/podman/contest-harness/setup.sh --dry-run   # root가 아니어도 된다. 바꿀 것만 보여 준다
deploy/podman/deploy.sh contest-harness --dry-run
```

배포 전에는 `Permission denied (publickey…)`와 `missing …`이 보인다. 정상이다.

## 1. root가 필요한 준비 (소유자, 한 번)

```sh
sudo bash deploy/podman/contest-harness/setup.sh --dry-run
sudo bash deploy/podman/contest-harness/setup.sh --deploy-key /home/eno74/.ssh/id_ed25519.pub
```

스크립트가 하는 일(하나하나 출력하고, 이미 되어 있으면 `ok`만 출력한다. 다시 돌려도 된다):

1. `/etc/subuid`·`/etc/subgid`에 contest의 범위가 없으면 더한다(ser8에는 이미 있다).
2. `/etc/harness/contest-egress.nft`와 `/etc/systemd/system/contest-egress.service`를 설치하고 켠다.
3. contest의 linger를 켠다.
4. `/home/contest/contest-harness/data`(700, contest)를 만든다.
5. `--deploy-key`를 주면 그 공개 키를 `/home/contest/.ssh/authorized_keys`에 더한다. `deploy.sh`가 `ssh contest@localhost`로 이미지와 유닛을 넣기 때문이다. 이 키를 가진 계정(eno74)은 contest의 파일(토큰과 모델 로그인 포함)을 읽을 수 있게 된다. `apps` 계정과 같은 관계다.

끝에 스크립트가 contest로 연결을 시험해 `127.0.0.1:22  blocked`, `example.com:443  open`을 보여 준다.

2의 규칙은 계정 전체에 걸리므로 옛 러너에도 걸린다. 옛 러너의 유닛은 이미 같은 사설 대역을 막고 있고(`IPAddressDeny=`), 대시보드를 공개 주소로 부르면 loopback도 쓰지 않는다. 설치한 뒤 옛 러너의 다음 실행(5분 간격)이 평소와 같은지 본다:

```sh
journalctl -u contest-runner -n 20 --no-pager
sudo nft list table inet contest_egress        # counter가 옛 러너 실행 때 늘면 그 연결이 막힌 것이다
```

옛 러너가 실패하면 `sudo bash deploy/podman/contest-harness/setup.sh --undo`로 규칙과 linger를 되돌리고, 옛 러너의 `CONTEST_DASHBOARD_URL`이 공개 주소인지 확인한다.

아래 단계에서 contest로 명령을 실행할 때 쓰는 함수(소유자의 셸에서):

```sh
as_contest() { sudo -iu contest env XDG_RUNTIME_DIR=/run/user/1006 "$@"; }
```

## 2. GitHub 조직과 토큰 (소유자)

하네스는 `ach route` 때 공모전마다 private 저장소를 만들고 push한다. 그 일만 할 수 있는 토큰을 준다.

1. 공모전 저장소만 둘 **전용 조직**을 만든다(이름은 소유자가 정한다. 이 문서와 설정 템플릿의 `REPLACE-WITH-CONTEST-ORG`가 그 자리다). 조직 설정에서 fine-grained personal access token을 허용한다.
2. fine-grained 토큰을 만든다. Resource owner: 그 조직. Repository access: All repositories(새로 만들 저장소라 고를 수 없다). Repository permissions: **Administration: Read and write**(저장소 만들기, Actions 끄기), **Contents: Read and write**(push), Metadata: Read-only(자동). 그 밖의 권한은 주지 않는다. 만료일을 둔다.
3. podman secret으로 넣는다. 토큰은 화면, 셸 기록, 명령 인자에 남지 않는다.

```sh
read -rs t && printf %s "$t" | as_contest podman secret create contest-harness-gh-token - ; unset t
as_contest podman secret ls
```

토큰을 바꿀 때: `as_contest podman secret rm contest-harness-gh-token` 뒤 위 명령, 그리고 `as_contest systemctl --user restart contest-harness`.

## 3. 배포 (eno74)

```sh
deploy/podman/deploy.sh contest-harness
```

이미지를 빌드해(guard 아래) contest로 옮기고, 유닛·egress 규칙·타이머 파일을 설치하고, 컨테이너를 띄워 `ach config get workspace`가 답하는지 본다. 타이머는 설치만 한다. 첫 시작 때 컨테이너가 데이터 볼륨에 하네스 체크아웃을 놓고, 설정 템플릿을 `data/config.json`으로 넣고, `ach init`과 `ach install`(omp 확장 연결)을 한다.

이후 명령은 이 함수로 줄여 쓴다(eno74. 소유자는 `ssh contest@localhost` 대신 `as_contest`):

```sh
# ${@@Q}: ssh는 인자를 이어 붙여 저쪽 셸에 넘기므로, 따옴표를 다시 입혀 보낸다
c() { ssh contest@localhost podman exec contest-harness "${@@Q}"; }
ct() { ssh -t contest@localhost podman exec -it contest-harness "${@@Q}"; }   # 터미널이 필요한 것
```

격리 확인(값은 [확인한 것](#확인한-것)의 표와 같아야 한다):

```sh
TS=$(ip -4 -o addr show tailscale0 | awk '{print $4}' | cut -d/ -f1)
GW=$(ip -4 route show default | awk '{print $3; exit}')
for u in http://127.0.0.1:8091/api/config http://$TS:8090/ http://$GW/ https://example.com/; do
  c curl -sS -o /dev/null -m 5 -w '%{http_code}\n' $u 2>&1 | tail -1      # 000 000 000 200
done
c sh -c 'id -u; grep -E "CapEff|NoNewPrivs" /proc/self/status; cat /sys/fs/cgroup/memory.max /sys/fs/cgroup/pids.max /sys/fs/cgroup/cpu.max'
ssh contest@localhost 'podman unshare nsenter -t "$(podman inspect -f {{.State.Pid}} contest-harness)" -n nft list table inet contest_egress'
```

## 4. 설정과 로그인 (소유자)

```sh
as_contest podman exec contest-harness ach config set github_org '<조직 이름>'
as_contest podman exec contest-harness git config --global user.name '<커밋에 남을 이름>'
as_contest podman exec contest-harness git config --global user.email '<커밋에 남을 메일>'
as_contest podman exec contest-harness gh auth status          # 토큰이 읽히는지
```

참가 자격(게이트가 읽는다). 호스트에서 파일을 직접 고친다. `## 참가 자격` 절만 채우고 `## 제출용 개인정보` 절은 비워 둔다([막지 못하는 것](#막지-못하는-것)):

```sh
sudoedit -u contest /home/contest/contest-harness/data/contests/Contest-Harness/data/profile.md
```

모델 로그인(한 번). 로그인 정보는 데이터 볼륨의 `/data/.omp` 아래에만 남는다. 컨테이너에는 브라우저도 열린 포트도 없으므로, 명령이 보여 주는 주소를 자기 브라우저에서 열고 터미널이 요구하는 값을 붙여 넣는다.

```sh
as_contest podman exec -it contest-harness omp login anthropic
as_contest podman exec contest-harness omp usage                # 로그인됐는지
as_contest podman exec contest-harness ach doctor               # 실패 0건. 경고 schedule은 정상
```

이 로그인은 이 컨테이너의 에이전트가 쓰고, 에이전트가 읽을 수 있다. API 키를 환경변수로 주는 방식은 쓰지 않는다.

## 5. 처음에는 게이트까지만

`auto_launch`가 `false`인 동안에는 어떤 실행도 공모전 세션을 띄우지 않는다. 그 상태에서 세 번에 나눠 본다.

모델 없이 수집만(공고 사이트로 나가는 요청만 생긴다):

```sh
c ach tick
c ach list --state discovered | head -20
```

정기 실행 한 번을 손으로(모델을 쓴다: 1차 거름, 게이트 최대 `gate_batch`건, 보드):

```sh
ssh contest@localhost systemctl --user start contest-harness-autorun.service   # 끝날 때까지 기다린다(기다리지 않으려면 --no-block)
ssh contest@localhost journalctl --user -u contest-harness-autorun -n 20 --no-pager
c sh -c 'tail -n 40 "$(ls -t $ACH_HOME/data/logs/autorun-*.log | head -1)"'
c ach list --state gate_pass
c cat /data/contests/Contest-Harness/BOARD.md
c ach capacity
```

게이트 판정(`ach show <id>`)을 몇 건 직접 읽어 본다. 판정이 믿을 만하면 타이머를 켠다:

```sh
ssh contest@localhost systemctl --user enable --now contest-harness-autorun.timer
ssh contest@localhost systemctl --user list-timers contest-harness-autorun.timer
```

여기까지는 저장소도 세션도 만들지 않는다. 공모전을 실제로 돌리는 것(`ach route`, `ach launch`, 나중에 `auto_launch`)은 게이트 판정을 몇 회차 본 뒤 소유자가 정한다. 메인 세션은 `ct ach chat`으로 연다.

## 운영

- 로그: 컨테이너는 `ssh contest@localhost journalctl --user -u contest-harness`, 정기 실행은 `-u contest-harness-autorun`과 `data/logs/autorun-*.log`, 공모전 세션은 `c ach peek <id>`.
- 다시 배포: `deploy/podman/deploy.sh contest-harness`. 컨테이너가 다시 뜨면 그 안의 headless 세션은 끝난다. 돌던 공모전은 `c ach reconcile`에 `missing`으로 보이고 `ach recover`로 같은 대화를 다시 연다. 직전 이미지로는 `deploy/podman/deploy.sh contest-harness --rollback`.
- 컨테이너를 다시 띄울 때는 `systemctl --user restart contest-harness`를 쓴다. `podman restart`는 egress 규칙을 넣는 단계를 건너뛴다(다음 정기 실행이 다시 넣고, 호스트의 규칙은 그대로 걸려 있다).
- 포크·omp·베이스 이미지 올리기: `Containerfile`의 `ACH_COMMIT`, `OMP_VERSION`·`OMP_SHA256`, 이미지 digest를 바꾸고 배포한다. 체크아웃은 시작할 때마다 이미지의 것으로 덮이고 `data/`의 설정·레지스트리·프로필과 보드는 남는다. 포크가 설정 키를 바꿨으면 `c ach doctor`가 알린다.
- 타이머 멈추기: `ssh contest@localhost systemctl --user disable --now contest-harness-autorun.timer`.

## 옛 러너에서 옮기기 (나중에, 소유자)

새 하네스의 게이트 판정을 충분히 본 뒤에 한다. 새 하네스는 대시보드에 보고하지 않으므로, 옛 러너를 멈추면 대시보드의 러너 상태는 30분 뒤부터 "보고 없음"이 된다.

1. 옛 러너를 멈춘다: `sudo systemctl disable --now contest-runner.timer`, 그리고 돌고 있으면 끝나기를 기다린다(`systemctl is-active contest-runner.service`).
2. 러너 토큰을 폐기한다: 대시보드 `server.env`의 `DASHBOARD_RUNNER_TOKEN`을 지우거나 새 값으로 바꾸고 대시보드를 다시 시작한다(대시보드 저장소의 절차). 옛 값으로는 더 인증되지 않는다.
3. 옛 환경 파일을 지운다: `sudo rm /etc/harness/contest-runner.env`. 그 안의 대체 백엔드 키(`CONTEST_FALLBACK_API_KEY`)를 다른 곳에서 쓰지 않으면 제공자 쪽에서도 폐기한다.
4. 옛 러너의 Claude CLI 로그인(`/home/contest/.claude`)을 더 쓰지 않으면 로그아웃한다.
5. 되돌릴 일이 없다고 판단한 뒤: `sudo rm /etc/systemd/system/contest-runner.service /etc/systemd/system/contest-runner.timer && sudo systemctl daemon-reload`, `sudo rm -rf /home/contest/harness-contest`.

옮긴 뒤 옛 러너로 돌아가려면: 5를 하기 전이라면 토큰과 환경 파일을 되살리고 `sudo systemctl enable --now contest-runner.timer`.

## 되돌리기

새 하네스만 내린다. 옛 러너는 이 배포가 건드리지 않았으므로 그대로다.

```sh
ssh contest@localhost '
  systemctl --user disable --now contest-harness-autorun.timer
  systemctl --user stop contest-harness-autorun.service contest-harness.service
  rm -f ~/.config/containers/systemd/contest-harness.container ~/.config/containers/systemd/contest-harness-egress.nft
  rm -f ~/.config/systemd/user/contest-harness-autorun.service ~/.config/systemd/user/contest-harness-autorun.timer
  systemctl --user daemon-reload'
```

소유자: GitHub에서 토큰을 폐기하고, 모델 제공자 쪽에서 이 로그인을 끊고, 필요하면 root 쪽도 되돌린다.

```sh
as_contest podman secret rm contest-harness-gh-token
sudo bash deploy/podman/contest-harness/setup.sh --undo     # egress 규칙과 linger. id 범위, 데이터, 키는 남긴다
```

데이터(`/home/contest/contest-harness/data`)는 남는다. 지우는 것은 소유자가 정한다.

## 확인한 것

이미지와 유닛의 플래그를 eno74 계정의 일회용 컨테이너로 시험했다(2026-12-03, ser8, podman 4.9.3). contest 계정에는 아무것도 넣지 않았고 root로 실행한 것은 없다. 같은 시험을 다시 하려면(root 필요 없음, 유닛 파일에서 플래그를 읽어 일회용 컨테이너를 띄우고 지운다):

```sh
guard -t 300 -m 4096 -p 400 -- deploy/podman/contest-harness/test-isolation.sh localhost/harness-contest-harness:<태그>
```

CI(`container` 작업)는 이 스크립트와 함께, ser8에서는 root가 필요한 `setup.sh`를 버리는 러너에서 실제로 돌린다: 규칙을 설치한 뒤 uid 1006이 `127.0.0.1:22`에 닿지 못하고 `example.com:443`에는 닿는지, 두 번째 실행이 아무것도 바꾸지 않는지, `--undo`가 되돌리는지.

| 무엇 | 컨테이너 안에서 본 것 |
|---|---|
| 규칙 전: tailnet 주소의 대시보드, 공유기 | `200`, `200` (pasta만으로는 열려 있다) |
| 규칙 후: `127.0.0.1:8091`(study), `127.0.0.1:8090`, `127.0.0.1:8222` | `000` (연결 거부. 컨테이너 자신의 loopback이다) |
| 규칙 후: tailnet 주소 `:8090`·`:22`, LAN 주소 `:8091`·`:22`, 공유기 `:80`, `10.0.0.1`, `172.16.0.1`, `169.254.169.254` | `000` (시간 초과) |
| 규칙 후: `https://example.com`, `https://api.github.com` | `200`, `200` |
| 사용자, 권한 | `uid=65532(contest)`, `CapEff`·`CapBnd` 0, `NoNewPrivs: 1`. `podman exec --user 0`도 `CapEff` 0 |
| 한도 | `memory.max=6442450944`, `memory.swap.max=0`, `pids.max=1024`, `cpu.max=400000 100000` |
| 마운트 | `/data` 하나와 읽기 전용 `/`. `/home`은 비어 있고 `/etc/harness`, `/run/podman`, docker 소켓은 없다. 환경변수의 비밀값은 `GH_TOKEN` 하나 |
| 호스트 규칙(`contest-egress.nft`) | 사용자 네임스페이스의 새 네트워크 네임스페이스에 그대로 넣고 시험: uid 1006은 loopback·`10/8`·`192.168/16`·`100.64/10`으로 시간 초과, `127.0.0.53:53`은 버려지지 않음(연결 거부), 다른 uid는 모두 열림. ser8의 실제 훅에 넣는 것은 소유자의 1단계다 |
| 유닛 | `DEPLOY_TARGET=local`로 이름만 바꾼 사본을 eno74의 사용자 관리자에 배포해 봄: 유닛 active, `ExecStartPost`가 넣은 규칙이 네임스페이스에 있음, 한도가 걸림(`--cgroups=split`), 규칙 파일이 없으면 컨테이너 유닛도 정기 실행 유닛도 실패하고 컨테이너는 남지 않음, 정기 실행이 겹치면 `flock`이 거절, `--rollback` 뒤에도 규칙이 있음. 끝난 뒤 유닛·이미지·디렉터리를 지웠다 |
| 하네스 | `ach doctor`: 체크아웃·버전·설정·runner·workspace ok(남는 실패는 git 작성자 정보, 4단계). `ach collect`가 규칙 아래에서 공고를 받아 온다. 로그인 전 `ach autorun`은 모델 호출에서 멈추고 종료 코드 1 |

모델 로그인, 실제 토큰으로 하는 `ach route`, 게이트 실행은 소유자의 계정이 있어야 해서 시험하지 않았다.
