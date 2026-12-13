# TODO

## 1. resume 실패 원인 확인
- 응답, `status`, 데몬 로그에 resume 결과와 이유를 표시하는 기능은 구현했다.
- JDTLS 재시작 통합 테스트를 실행한다.
- `spider-ups/na-mig-start`(57s)와 `consent-client-api`(33s)에서 관측한 `resumed=false`를 재현하고 `resumeReason`과 `resumeDetail`로 원인을 확인한다.

## 2. workspaces 캐시 정리 (별도 세션)
- 최초 확인 당시 `~/.cache/jman/workspaces`에 177개 디렉터리, 약 54GB가 있었다. identity가 바뀔 때마다 늘어나고 정리하는 코드가 없다.
- 오래되었거나 더 쓰이지 않는 디렉터리를 정리하는 정책을 정하고 구현한다.
