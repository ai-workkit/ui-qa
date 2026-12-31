module github.com/ai-workkit/ui-qa

go 1.27

// 워커의 npm 패키지에 다른 모듈의 Go 코드가 들어 있다.
ignore ./worker/node_modules

require (
	github.com/ai-workkit/bot-record v0.1.2-0.20261229172504-e123192000be
	github.com/tdewolff/parse/v2 v2.25.0
	github.com/yuin/goldmark v1.8.8
	go.yaml.in/yaml/v4 v4.0.0
)
