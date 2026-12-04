# 컨테이너로 도는 서비스 (ser8, `apps` 계정)

ser8의 서비스를 하나씩 rootless Podman 컨테이너로 옮긴다. 첫 번째는 study이고(옮기는 절차: `docs/study-container-cutover.md`), stocks, 대시보드가 같은 방식으로 뒤따른다. 이 문서는 그 방식과, 다음 서비스를 더하는 순서다.

contest-runner의 뒤를 잇는 contest-harness는 같은 방식과 같은 배포 스크립트를 쓰되 ser8이 아니라 전용 VM의 `contest` 계정에서 돌고, 격리를 더 건다(셸을 쓰는 에이전트라서). 그쪽은 `docs/contest-harness.md`에 따로 적었다.

## 방식

| 무엇 | 어디 | 메모 |
|---|---|---|
| 실행 계정 | `apps` (uid 1008) | 컨테이너는 모두 이 계정의 rootless Podman으로 돈다. root 권한도, 다른 서비스 계정의 홈도 없다. linger가 켜져 있어 부팅하면 사용자 관리자가 뜨고 컨테이너도 뜬다. vaultwarden은 자기 계정에서 따로 돌고 여기에 들어오지 않는다 |
| 이미지 | `deploy/podman/<서비스>/Containerfile` | 다단계 빌드. 실행 단계는 `gcr.io/distroless/static-debian12:nonroot`(CA 인증서와 tzdata만, 셸 없음), 사용자 65532. 실행 파일과 필요한 파일만 넣는다. 빌드 컨텍스트는 저장소 루트이고 `.containerignore`가 비밀값·데이터·빌드 산출물을 뺀다 |
| 유닛 | `deploy/podman/<서비스>/<이름>.container` | Quadlet 파일. `~apps/.config/containers/systemd/`에 두면 `daemon-reload` 때 사용자 유닛 `<이름>.service`가 생긴다. `systemctl --user enable`은 하지 않는다: `[Install] WantedBy=default.target`이 부팅 때 띄운다 |
| 배포 설정 | `deploy/podman/<서비스>/deploy.conf` | `IMAGE`, `HEALTH_URL`(포트가 없는 서비스는 대상 계정에서 실행할 `HEALTH_CMD`), `REQUIRED`(유닛이 쓰는 홈 아래 경로), `REPLACES`(대신하는 system 유닛). 필요할 때만: `TARGET`(apps가 아닌 계정이나 다른 기계의 ssh 대상), `RUN_AS`(ssh로 들어가는 계정과 서비스를 돌리는 계정이 다를 때 그 계정. 로그인이 없어 `sudo -u`로 실행한다), `BUILD_ON=target`(이미지를 ser8이 아니라 대상 기계에서 빌드한다. 아키텍처가 다를 때), `REQUIRED_SECRETS`(있어야 하는 podman secret), `FILES`(유닛 옆에 같이 설치할 파일), `USER_UNITS`(`~/.config/systemd/user/`에 설치만 하는 타이머 등) |
| 배포 | `deploy/podman/deploy.sh <서비스>` | eno74가 ser8에서 실행. 아래 |
| 호스트 파일 | `/home/apps/<서비스>/` | `server.env`(600), 키 파일(600), `data/`(700). 모두 apps 소유. 배포 스크립트는 읽지도 복사하지도 않고 있는지만 본다 |
| 로그 | `journalctl --user -u <이름>` (apps로) | 컨테이너 출력은 journald로 간다 |

### 유닛에 넣는 것

study의 `deploy/podman/study/study.container`를 복사해 바꾼다. 빠뜨리지 않을 것:

- `Image=localhost/<이미지>:current`, `Pull=never`: 레지스트리에서 받지 않는다. `deploy.sh`가 넣어 준 이미지만 쓴다.
- `Network=pasta`, `PublishPort=127.0.0.1:<포트>:<포트>`: loopback에만 연다. podman 4.9의 기본값 slirp4netns를 지나면 컨테이너 안에서 보는 상대 주소가 `10.0.2.100`이 되어, loopback 연결에서만 `CF-Connecting-IP`를 믿는 서버(study의 요청 수 제한)가 모든 사용자를 한 주소로 센다. pasta로는 `127.0.0.1`로 보인다. pasta는 호스트의 loopback(vaultwarden 등)에도 닿지 않는다.
- `UserNS=keep-id:uid=65532,gid=65532`: 호스트의 apps가 컨테이너 안의 65532다. 그래서 `/home/apps/<서비스>/data`의 파일은 호스트에서 apps 소유로 보이고(백업·복사가 그대로 된다) 안에서는 서버의 것이다.
- `Volume=`은 쓸 디렉터리 하나와 읽기 전용(`:ro`) 키 파일만. `ReadOnly=true`로 나머지 파일 시스템은 읽기 전용이다(`/tmp`, `/run`은 podman이 tmpfs로 준다).
- `EnvironmentFile=%h/<서비스>/server.env`, 그리고 컨테이너 안 경로(주소, 데이터 디렉터리, 키 파일)는 `Environment=`로. podman은 `--env`를 `--env-file`보다 우선하므로 `server.env`에 남은 호스트 경로가 서버를 엉뚱한 곳으로 보내지 못한다. **podman의 env 파일은 따옴표를 벗기지 않는다**(`KEY="x"`면 값이 `"x"`). systemd의 `EnvironmentFile`과 다르다.
- `DropCapability=ALL`, `NoNewPrivileges=true`, `PidsLimit=`, `PodmanArgs=--memory=… --memory-swap=… --stop-timeout=… --umask=0077`. apps의 사용자 관리자에는 cpu·memory·pids 컨트롤러가 위임되어 있어 한도가 실제로 걸린다.
- `[Service] Restart=on-failure`, `TimeoutStopSec=`은 `--stop-timeout`보다 길게.

podman 4.9의 Quadlet은 모르는 키가 있으면 유닛을 만들지 않는다(`StopTimeout=`, `Memory=`는 5.x 키라 4.9에는 없다). 설치 전에 확인:

```sh
d=$(mktemp -d); cp deploy/podman/<서비스>/<이름>.container "$d"/
QUADLET_UNIT_DIRS=$d /usr/libexec/podman/quadlet -dryrun -user; rm -rf "$d"
```

### egress

system 유닛은 `IPAddressDeny=`로 사설 대역과 tailnet 대역(대시보드 `100.88.225.5`)으로 나가는 패킷을 커널에서 막았다. rootless 사용자 유닛은 그것을 쓸 수 없고, pasta는 LAN과 tailnet에 닿는다. 그래서 root가 apps 계정 전체에 nftables 규칙을 건다(`deploy/podman/apps-egress.nft`, `apps-egress.service`): uid 1008이 사설 대역으로 새 연결을 여는 것을 버린다. 컨테이너가 나가는 연결은 호스트에서 pasta의 소켓이고, pasta는 apps로 돈다. 설치는 `docs/study-container-cutover.md`의 1단계. tailnet에 닿아야 하는 서비스(예: 대시보드 API를 부르는 것)가 생기면 그 주소·포트 하나만 규칙 앞에 `accept`로 더한다. 대역 전체를 열지 않는다.

### 배포 스크립트

```sh
deploy/podman/deploy.sh study --dry-run        # 할 일만 보여 준다. 읽기만 하는 검사(아래)는 실제로 한다
deploy/podman/deploy.sh study                  # 빌드 → apps로 옮김 → 유닛 설치 → 재시작 → 상태 확인
deploy/podman/deploy.sh study --install-only   # 재시작하지 않는다(처음 옮길 때)
deploy/podman/deploy.sh study --rollback       # 직전 이미지로 되돌리고 재시작
```

1. 검사: `REPLACES`의 system 유닛이 아직 돌면 멈춘다(`--install-only`는 된다). `REQUIRED`가 apps 홈에 없으면 멈춘다. 커밋하지 않은 변경이 있으면 멈춘다(`--allow-dirty`로 넘기면 태그에 `-dirty`가 붙는다).
2. `podman build`(guard 아래: 30분, 6GB, 300 프로세스)로 `<IMAGE>:<커밋>`을 만든다.
3. `podman save | ssh apps@localhost podman load`. apps 쪽에서 `:current`를 `:previous`로, 새 이미지를 `:current`로 하고 `<IMAGE>`의 그 밖의 태그와, 그래서 이름이 없어진 `<IMAGE>` 버전만 지운다(`podman image prune`은 쓰지 않는다: 다른 이름 없는 이미지, `DEPLOY_TARGET=local`이면 빌드 캐시까지 지운다). 빌드한 쪽의 복사본도 지운다.
4. Quadlet 파일(과 `FILES`)을 `~apps/.config/containers/systemd/`에, `USER_UNITS`를 `~apps/.config/systemd/user/`에 넣고 `systemctl --user daemon-reload`, 유닛이 생겼는지 확인. `USER_UNITS`는 켜지 않는다.
5. `systemctl --user restart`, `HEALTH_URL`이 200을 줄 때까지(또는 `HEALTH_CMD`가 성공할 때까지) 60초 기다린다. 안 되면 유닛의 마지막 로그를 보여 주고 실패로 끝난다. 되돌리기는 `--rollback`.

`DEPLOY_TARGET=local`이면 apps 대신 지금 사용자로 한다(시험용: 다른 포트·이름으로 바꾼 서비스 디렉터리를 만들어 eno74의 사용자 관리자에서 돌려 본다. 끝나면 유닛·이미지·디렉터리를 지운다).

`BUILD_ON=target`인 서비스(contest-harness)는 2와 3이 다르다. `git archive`로 커밋된 파일을 대상 기계에 보내 거기서 ssh로 들어간 계정이 빌드하고(1시간 한도), 같은 기계 안에서 `podman save | sudo -u <RUN_AS> podman load`로 넘긴 뒤 빌드한 계정의 복사본을 지운다. ser8에서는 이미지를 빌드하지 않는다. `--allow-dirty`는 git이 추적하는 파일의 변경만 보낸다.

## 다음 서비스를 더하는 순서

1. `deploy/podman/<서비스>/`에 `Containerfile`, `<이름>.container`, `deploy.conf`를 study 것을 본떠 만든다. 다른 저장소의 서비스(대시보드, stocks)라면 `deploy/podman/deploy.sh`와 이 구성을 그 저장소에 복사한다.
2. 포트는 지금 system 유닛이 쓰는 loopback 포트를 그대로 쓴다. 터널 설정을 건드리지 않아도 된다.
3. 서버가 `0.0.0.0`에서 듣게 컨테이너 안의 주소를 `Environment=`로 준다(밖에서는 `PublishPort`가 loopback으로 묶는다).
4. Quadlet 파일을 위의 `-dryrun`으로 확인하고, `DEPLOY_TARGET=local`로 다른 포트에서 한 번 띄워 본다.
5. 옮기기: study의 `docs/study-container-cutover.md`와 같은 순서(소유자가 apps 홈 준비 → `--install-only` → 옛 유닛 멈춤 → 데이터 복사 → 시작 → 확인, 되돌리기 절차 포함).
6. 다 옮긴 서비스의 옛 system 유닛, 사용자, sudoers 줄은 되돌릴 필요가 없어진 뒤 지운다.

타이머로 도는 작업과 계정 홈의 로그인 상태를 쓰는 프로그램은 contest-harness가 예다(`docs/contest-harness.md`): 상주 컨테이너에 사용자 타이머가 `podman exec`로 일을 시키고, 로그인 상태는 컨테이너의 데이터 볼륨에 둔다.
