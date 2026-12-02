# TODO

## 1. resume 실패 이유 노출
- checkpoint가 있어도 `resumed=false`인 경우가 있다 (`spider-ups/na-mig-start` 57s, `consent-client-api` 33s). 원인을 모른다.
- 왜 resume하지 못했는지 응답이나 `status`에서 알 수 있게 한다.
- 이를 이용해 위 두 건의 원인을 먼저 확인한다.

## 2. workspaces 캐시 정리
- `~/.cache/jman/workspaces`가 177개, 약 54GB다. identity가 바뀔 때마다 늘어나고 정리하는 코드가 없다.
- 오래되었거나 더 쓰이지 않는 디렉터리를 정리하는 정책이 필요하다.
