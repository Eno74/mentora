# 배포

study의 환경 파일과 systemd 배포 절차를 설명한다.

## 소유자가 준비할 것

| 무엇 | 어디에 쓰나 | 메모 |
|---|---|---|
| DNS `study.eno74.party` | study: 브라우저가 접속하는 주소 | Cloudflare Tunnel의 공개 호스트 이름으로 만든다(study 3). 터널이 CNAME을 만든다 |
| Google OAuth 클라이언트 | study: Google 로그인 | "웹 애플리케이션" 유형. 승인된 리디렉션 URI는 `https://study.eno74.party/api/auth/callback` 하나. 범위는 `openid`, `email`뿐이다. 대시보드의 클라이언트와 **따로** 만든다 |
| 마스터 암호화 키 | study: 사용자 API 키 암호화 | `openssl rand -base64 32`. ser8에서 만들어 그 자리에 둔다. 다른 곳으로 복사하지 않는다 |
| 허용할 Google 계정 목록 | study: 누가 로그인할 수 있나 | `STUDY_ALLOWED_EMAILS`. 처음에는 본인 주소만 |

# study

저장소 루트에서 배포한다.

```sh
deploy/podman/deploy.sh study --dry-run    # 할 일만 보여 준다
deploy/podman/deploy.sh study              # 빌드 → 서비스 계정으로 옮김 → 재시작 → 상태 확인
deploy/podman/deploy.sh study --rollback   # 직전 이미지로 되돌림
deploy/podman/deploy.sh study-convert      # 한글·PPTX를 PDF로 바꾸는 변환기(네트워크 없음)
```

변환기와 study는 서비스 계정 홈의 `study/convert`(권한 700)를 함께 쓴다. 처음 한 번 서비스 계정으로 `mkdir -m 700 ~/study/convert`를 하고, 변환기를 먼저 배포한다. 커밋하지 않은 변경이 있으면 스크립트가 멈춘다. 환경 파일, 마스터 키, 데이터는 읽거나 복사하지 않는다. 방식은 [containers.md](containers.md)에 있다.

> study는 지금 apps 계정의 rootless 컨테이너로 돈다(`docs/containers.md`, 옮긴 절차 `docs/study-container-cutover.md`). 배포는 `deploy/podman/deploy.sh study`로 한다. 아래 1단계와 4·5단계(study 사용자, system 유닛, `scripts/deploy.ps1`)는 옮기기 전 방식이라 되돌리기에만 쓴다. 환경 파일과 마스터 키는 `/home/apps/study/`에 있다. 2·3단계의 값(Google 클라이언트, 환경 파일의 이름들, 터널)과 6단계의 확인은 그대로다.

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

유닛은 프로세스를 가둔다: 다른 홈 디렉터리(`/home/dashboard` 포함)는 보이지 않고, 자기 디렉터리는 읽기 전용이며 `data/`만 쓸 수 있다. 사설 대역과 tailnet 대역(100.64.0.0/10)으로는 패킷이 나가지 않으므로 tailnet의 대시보드에 닿을 수 없다.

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

## 운영 메모

- **백업은 아직 없다.** 대시보드와 달리 study 서버가 데이터베이스를 스스로 복사하지 않는다. 필요하면 `data/study.db`(`sqlite3 study.db ".backup ..."`)와 `data/materials/`를 같이 백업한다.
- study를 모두에게 열 때는 `STUDY_ALLOWED_EMAILS=*`로 바꾸고 다시 시작한다. 목록에서 뺀 계정은 다시 시작한 뒤 바로 접근을 잃는다(세션도, 위젯 토큰도).
- Google 로그인은 실제 Google로 확인한 적이 없다(OAuth 클라이언트가 없었다). 로컬에서는 Google을 흉내 낸 테스트 서버로만 흐름을 확인했다. 첫 배포에서 로그인이 안 되면 리디렉션 URI가 위 주소와 글자 하나까지 같은지 먼저 본다.
- ser8에서 이 저장소의 테스트를 돌릴 일이 있으면 `scripts/test.sh`로만 돌린다(`docs/development.md`의 '테스트'). 2026-11-25에 한도 없이 돌린 테스트 하나가 이 기계의 메모리를 다 썼다.
