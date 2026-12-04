.PHONY: test build e2e-bos ui-panel app-terminal
test:
	cd pos && go test -race -count=1 ./...
	cd simuladores/fcc && go test -race -count=1 ./...
	cd simuladores/host && go test -race -count=1 ./...
	cd simuladores/tg && go test -race -count=1 ./...
build:
	mkdir -p bin
	cd pos && CGO_ENABLED=0 go build -o ../bin/pos ./cmd/pos
	cd simuladores/fcc && CGO_ENABLED=0 go build -o ../../bin/sim-fcc .
	cd simuladores/host && CGO_ENABLED=0 go build -o ../../bin/sim-host .
	cd simuladores/tg && CGO_ENABLED=0 go build -o ../../bin/sim-tg .
	cd herramientas/sonda && CGO_ENABLED=0 go build -o ../../bin/sonda .
e2e-bos: ## prueba de extremo a extremo del modo BOS: binario del POS contra bin/sim-host (puertos 18080 y 19000)
	herramientas/e2e-bos.sh

ui-panel: ## pruebas de interfaz del panel (Playwright contra bin/pos + bin/sim-fcc; puertos 24710 y 28080)
	herramientas/ui-panel/run.sh

app-terminal: ## app Android de pista: pruebas unitarias + APK de depuración (requiere JDK 17 y Android SDK 35)
	cd app-terminal && ./gradlew --no-daemon testDebugUnitTest assembleDebug
