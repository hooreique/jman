# TODO

## 1. Gradle 모델 캐시
- resume 후에도 매번 `modelLoad`가 1.5~13.5s 걸린다 (재시작 후 시간의 30~50%).
- 빌드 입력이 같으면 모델 재로드를 건너뛰도록 한다.
- 무효화 조건과 저장 위치는 정해야 한다.

## 2. resume 실패 이유 노출
- checkpoint가 있어도 `resumed=false`인 경우가 있다 (`spider-ups/na-mig-start` 57s, `consent-client-api` 33s). 원인을 모른다.
- 왜 resume하지 못했는지 응답이나 `status`에서 알 수 있게 한다.
- 이를 이용해 위 두 건의 원인을 먼저 확인한다.

## 3. workspaces 캐시 정리
- `~/.cache/jman/workspaces`가 177개, 약 54GB다. identity가 바뀔 때마다 늘어나고 정리하는 코드가 없다.
- 오래되었거나 더 쓰이지 않는 디렉터리를 정리하는 정책이 필요하다.
