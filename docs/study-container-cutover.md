# study를 컨테이너로 옮기기 (한 번만)

system 유닛 `study`(`/home/study/harness-study`, `deploy/study.service`)에서 apps 계정의 rootless 컨테이너(`deploy/podman/study/study.container`, 사용자 유닛 `study.service`)로 옮긴다. 방식은 `docs/containers.md`.

- 포트는 그대로 `127.0.0.1:8091`이다. 터널(`study.eno74.party` → `http://127.0.0.1:8091`)은 바꾸지 않는다.
- `sudo`가 필요한 단계는 소유자가 한다(**소유자**). 나머지는 eno74가 저장소 루트에서 한다(**eno74**).
- 멈추는 시간은 4단계(데이터 복사)에서 5단계(시작)까지다. 데이터 크기만큼 걸린다: `sudo du -sh /home/study/harness-study/data`.
- 옛 디렉터리 `/home/study/harness-study`는 지우지 않는다. 되돌리기(아래)가 그것을 쓴다.

## 0. 미리 보기 (eno74)

```sh
git switch main && git pull
deploy/podman/deploy.sh study --dry-run
```

`study.service is still active`와 `missing /home/apps/study/...`가 보이면 정상이다(아직 옮기기 전).

## 1. egress 규칙 (소유자, 한 번)

apps 계정의 프로세스(컨테이너 포함)가 LAN·tailnet으로 새 연결을 열지 못하게 한다. 옛 유닛의 `IPAddressDeny=`를 대신한다.

```sh
sudo install -d -m 755 /etc/harness
sudo install -m 644 deploy/podman/apps-egress.nft /etc/harness/apps-egress.nft
sudo install -m 644 deploy/podman/apps-egress.service /etc/systemd/system/apps-egress.service
sudo systemctl daemon-reload
sudo systemctl enable --now apps-egress.service
```

확인(eno74): 첫 줄은 `blocked`, 둘째 줄은 `open`이어야 한다.

```sh
ssh apps@localhost 'timeout 3 bash -c "</dev/tcp/<대시보드의 tailnet 주소>/<포트>" 2>/dev/null && echo open || echo blocked'
ssh apps@localhost 'timeout 5 bash -c "</dev/tcp/accounts.google.com/443" 2>/dev/null && echo open || echo blocked'
```

## 2. apps 홈 준비 (소유자)

비밀값은 화면에 나오지 않는다. 아래 명령이 보여 주는 것은 변수 이름뿐이다.

```sh
sudo install -d -m 700 -o apps -g apps /home/apps/study /home/apps/study/data

# 마스터 키를 어떻게 두었는지(이름만 나온다): STUDY_MASTER_KEY_FILE 이면 A, STUDY_MASTER_KEY 이면 B
sudo grep -oE '^STUDY_MASTER_KEY(_FILE)?=.' /home/study/harness-study/server.env | cut -d= -f1
```

A. 키가 파일에 있을 때(`docs/deploy.md`의 권장):

```sh
sudo install -m 600 -o apps -g apps \
  "$(sudo sed -n 's/^STUDY_MASTER_KEY_FILE=//p' /home/study/harness-study/server.env)" \
  /home/apps/study/master.key
```

B. 키가 `server.env`에 바로 있을 때:

```sh
sudo install -m 600 -o apps -g apps /dev/null /home/apps/study/master.key
sudo sh -c "sed -n 's/^STUDY_MASTER_KEY=//p' /home/study/harness-study/server.env | tr -d '\"' > /home/apps/study/master.key"
```

환경 파일: 호스트 경로와 키 줄을 뺀 나머지를 옮긴다. 주소·데이터 디렉터리·화면 경로·키 파일 경로는 유닛이 컨테이너 안의 값으로 준다.

```sh
sudo install -m 600 -o apps -g apps /dev/null /home/apps/study/server.env
sudo sh -c "grep -vE '^(STUDY_ADDR|STUDY_DATA_DIR|STUDY_WEB_DIR|STUDY_MASTER_KEY|STUDY_MASTER_KEY_FILE)=' /home/study/harness-study/server.env > /home/apps/study/server.env"

# podman은 따옴표를 벗기지 않는다. 이름이 나오면 그 줄의 따옴표를 지운다(sudoedit /home/apps/study/server.env)
sudo grep -E '^[A-Za-z_][A-Za-z0-9_]*=["'\'']' /home/apps/study/server.env | cut -d= -f1
# 남은 이름 확인(값은 나오지 않는다): STUDY_PUBLIC_URL, GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, STUDY_ALLOWED_EMAILS
sudo grep -oE '^[A-Za-z_][A-Za-z0-9_]*=' /home/apps/study/server.env
sudo ls -la /home/apps/study
```

## 3. 이미지와 유닛 설치, 시작은 하지 않음 (eno74)

```sh
deploy/podman/deploy.sh study --install-only
```

빌드에 몇 분 걸린다. 이 단계 뒤 ser8이 다시 부팅되면 부팅 때 두 유닛이 같은 포트를 두고 다툰다. 3단계부터 5단계까지는 이어서 한다.

## 4. 옛 유닛 멈추고 데이터 복사 (소유자)

멈춘 뒤에 복사해야 SQLite 파일(`study.db`, `-wal`, `-shm`)이 한 시점의 것이 된다. 실행 중이던 요약 작업은 대기열로 돌아가 컨테이너에서 이어서 돈다.

```sh
sudo systemctl disable --now study
sudo rsync -a --delete /home/study/harness-study/data/ /home/apps/study/data/
sudo chown -R apps:apps /home/apps/study/data
sudo chmod 700 /home/apps/study/data
```

## 5. 시작과 확인 (eno74)

```sh
ssh apps@localhost systemctl --user start study
curl -fsS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8091/api/config     # 200
ssh apps@localhost systemctl --user is-active study                              # active
ssh apps@localhost journalctl --user -u study -n 20 --no-pager                   # listening on [::]:8091
```

브라우저에서 `https://study.eno74.party`: Google 로그인 → 과목과 노트가 그대로 있는지 → 설정에서 저장된 키가 보이는지(마스터 키가 맞으면 보인다) → 작은 PDF를 올려 요약까지.

이후 배포는 `deploy/podman/deploy.sh study`로 한다. `scripts/deploy.ps1`의 study 대상은 옛 유닛으로 배포하므로 쓰지 않는다.

## 되돌리기

컨테이너를 멈추고 부팅 때 뜨지 않게 한 뒤(eno74):

```sh
ssh apps@localhost 'systemctl --user stop study && rm ~/.config/containers/systemd/study.container && systemctl --user daemon-reload'
```

컨테이너에서 바뀐 데이터를 살릴 때만(소유자. 아니면 건너뛴다. 옛 디렉터리는 옮기기 직전 상태다):

```sh
sudo rsync -a --delete /home/apps/study/data/ /home/study/harness-study/data/
sudo chown -R study:study /home/study/harness-study/data
```

옛 유닛 시작(소유자):

```sh
sudo systemctl enable --now study
curl -fsS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8091/api/config     # 200
```

이미지만 직전 것으로 되돌릴 때(옮긴 뒤의 배포가 잘못됐을 때)는 `deploy/podman/deploy.sh study --rollback`.

## 정리 (소유자, 컨테이너로 며칠 문제없이 돈 뒤)

되돌릴 일이 없다고 판단한 뒤에만 한다.

```sh
sudo rm /etc/systemd/system/study.service /etc/sudoers.d/study
sudo systemctl daemon-reload
# 옛 디렉터리(데이터 사본과 server.env, master.key가 있다). 백업이 필요하면 먼저
sudo rm -rf /home/study/harness-study
```
