GOOS := $(shell go env GOOS)
GOARCH := $(shell go env GOARCH)

HELM_CHART := ./deploy/charts/opampcommander
HELM_CI_VALUES := $(wildcard $(HELM_CHART)/ci/*-values.yaml)

.PHONY: lint lint-fix prebuilt-doc prebuilt-proto build-dev prebuilt-mock generate start-mongodb stop-mongodb clean-mongodb-data start-kafka stop-kafka clean-kafka start-dev-services stop-dev-services clean-dev-services run-dev-server run-standalone debug-server debug-server-console build unittest test test-e2e test-e2e-kafka test-e2e-basic test-e2e-selectors test-e2e-liveness test-e2e-conformance bench-liveness release docker docker-image helm-lint helm-template helm-package

all: prebuilt-doc build

.PHONY: grafana-demo grafana-demo-stop grafana-demo-logs grafana-kind-demo
grafana-demo:
	cd plugins/grafana && npm ci
	$(MAKE) -C plugins/grafana build
	python3 plugins/grafana/demo/run.py

grafana-demo-stop:
	python3 plugins/grafana/demo/run.py stop

grafana-demo-logs:
	python3 plugins/grafana/demo/run.py logs

grafana-kind-demo:
	cd plugins/grafana && npm ci
	python3 plugins/grafana/demo/run.py kind

lint:
	golangci-lint run

lint-fix:
	golangci-lint run --fix

prebuilt-doc:
	swag init -o ./pkg/apiserver/docs -g ./cmd/apiserver/main.go --parseDependency --parseInternal

build-dev: prebuilt-doc
	goreleaser build --snapshot --clean --single-target

prebuilt-mock:
	mockery

prebuilt-proto:
	buf generate

generate: prebuilt-doc prebuilt-proto prebuilt-mock

gen-remoteconfigschema:
	./hack/gen-remoteconfigschema.sh

start-mongodb:
	@mkdir -p ./default.mongodb
	@docker run -d --name mongodb-dev \
		-p 27017:27017 \
		-v $(PWD)/default.mongodb:/data/db \
		mongo:4.4 --replSet rs0 --bind_ip_all || docker start mongodb-dev
	@echo "MongoDB 4.4 started (replica set rs0) with data persisted in ./default.mongodb"
	@echo "Waiting for MongoDB to accept connections..."
	@until docker exec mongodb-dev mongo --quiet --eval "db.runCommand({ ping: 1 }).ok" >/dev/null 2>&1; do sleep 1; done
	@docker exec mongodb-dev mongo --quiet --eval \
		"try { rs.status().ok } catch (e) { rs.initiate({_id:'rs0',members:[{_id:0,host:'localhost:27017'}]}) }" \
		>/dev/null
	@echo "Replica set rs0 initiated (transactions enabled)"

stop-mongodb:
	@docker stop mongodb-dev || true
	@echo "MongoDB stopped (data preserved in ./default.mongodb)"

clean-mongodb-data:
	@docker stop mongodb-dev || true
	@docker rm mongodb-dev || true
	@rm -rf ./default.mongodb
	@echo "MongoDB container and data removed"

start-kafka:
	@docker run -d --name kafka-dev \
		-p 9092:9092 \
		-e KAFKA_BROKER_ID=1 \
		-e KAFKA_LISTENERS=PLAINTEXT://0.0.0.0:9092 \
		-e KAFKA_ADVERTISED_LISTENERS=PLAINTEXT://localhost:9092 \
		-e KAFKA_ZOOKEEPER_CONNECT=zookeeper:2181 \
		-e KAFKA_AUTO_CREATE_TOPICS_ENABLE=true \
		confluentinc/cp-kafka:7.5.0 || docker start kafka-dev
	@echo "Kafka started on port 9092"

stop-kafka:
	@docker stop kafka-dev || true
	@echo "Kafka stopped"

clean-kafka:
	@docker stop kafka-dev || true
	@docker rm kafka-dev || true
	@echo "Kafka container removed"

start-dev-services: start-mongodb start-kafka
	@echo "Development services (MongoDB and Kafka) started"

stop-dev-services: stop-mongodb stop-kafka
	@echo "Development services stopped"

clean-dev-services: clean-mongodb-data clean-kafka
	@echo "Development services cleaned"

run-dev-server: build-dev start-dev-services
	@sleep 2
	go run ./cmd/apiserver/main.go --config ./configs/apiserver/dev.yaml

run-standalone: build-dev
	@echo "Starting server in standalone mode (in-memory store, no MongoDB/Kafka)..."
	go run ./cmd/apiserver/main.go --config ./configs/apiserver/standalone.yaml

debug-server: start-dev-services
	@echo "Starting debug server with delve..."
	@echo "MongoDB and NATS should be running. Connect your debugger to localhost:2345"
	@sleep 2
	dlv debug ./cmd/apiserver/main.go --headless --listen=:2345 --api-version=2 --accept-multiclient -- --config ./configs/apiserver/dev.yaml

debug-server-console: start-dev-services
	@echo "Starting debug server in console mode..."
	@sleep 2
	dlv debug ./cmd/apiserver/main.go -- --config ./configs/apiserver/dev.yaml

build: prebuilt-doc
	goreleaser build

unittest:
	go test -short ./... -coverprofile=coverage.txt

test:
	go test -race ./... -coverprofile=coverage.txt

test-e2e:
	@echo "Running E2E tests (requires Docker)..."
	@echo "This may take 10-15 minutes..."
	@echo "Note: E2E tests run without -race flag due to known issues in external Kafka library (IBM/sarama)"
	go test -tags=e2e ./test/e2e/... -v -timeout=20m

.PHONY: test-e2e-controlplane
test-e2e-controlplane:
	bash test/e2e/controlplane/run.sh

test-e2e-kafka:
	@echo "Running Kafka E2E tests only..."
	go test -tags=e2e ./test/e2e/apiserver -run TestE2E_APIServer_Kafka -v -timeout=15m

test-e2e-basic:
	@echo "Running basic E2E tests only..."
	go test -tags=e2e ./test/e2e/apiserver -run "TestE2E_APIServer_WithOTelCollector|TestE2E_APIServer_MultipleCollectors" -v -timeout=10m

test-e2e-selectors:
	@echo "Running the server-side selector E2E tests only..."
	go test -tags=e2e ./test/e2e/apiserver -run "TestE2E_Selectors|TestE2E_NamespacedListings_ScopedToTheirNamespace" -v -timeout=10m

test-e2e-liveness:
	@echo "Running the agent-liveness Redis outage E2E test only..."
	go test -tags=e2e ./test/e2e/apiserver -run TestE2E_APIServer_RedisLivenessSurvivesRedisOutage -v -timeout=12m

test-e2e-conformance:
	@echo "Running the OpAMP conformance/interop E2E suite only..."
	go test -tags=e2e ./test/e2e/apiserver -run TestE2E_Conformance -v -timeout=10m

.PHONY: test-e2e-supervisor-policy
test-e2e-supervisor-policy:
	OPAMP_TEST_SUPERVISOR_POLICY=1 go test -tags=e2e ./test/e2e/apiserver -run '^TestE2E_SupervisorConnectionSettingsPolicy$$' -parallel=1 -v -timeout=15m

bench-liveness:
	@echo "Measuring what a heartbeat costs the database (writes per heartbeat, by shape)..."
	go test ./pkg/apiserver/domain/agent/service -run XXX -bench BenchmarkHeartbeatWriteCost -benchtime 2000x

.PHONY: helm-deps
helm-deps:
	helm repo add grafana-community https://grafana-community.github.io/helm-charts
	helm dependency build $(HELM_CHART) --skip-refresh

helm-lint: helm-deps
	helm lint $(HELM_CHART)
	@for values in $(HELM_CI_VALUES); do \
		echo "==> helm lint with $$values"; \
		helm lint $(HELM_CHART) -f $$values || exit 1; \
	done

helm-template: helm-deps
	@for values in $(HELM_CI_VALUES); do \
		echo "==> helm template with $$values"; \
		helm template opampcommander $(HELM_CHART) -f $$values || exit 1; \
	done

helm-package: helm-deps
	helm package $(HELM_CHART) --destination ./dist

release:
	goreleaser release --rm-dist

docker:
	goreleaser

docker-image:
	@if [ -z "$(TAG)" ]; then \
		echo "Error: TAG is required"; \
		echo "Usage: make docker-test TAG=<tag>"; \
		echo "Example: make docker-test TAG=test-v1.0.0"; \
		exit 1; \
	fi
	@echo "Building Docker images with tag: $(TAG)"
	@echo "==========================================="
	@GORELEASER_CURRENT_TAG=$(TAG) goreleaser release --snapshot --clean --skip=publish
	@echo ""
	@echo "==========================================="
	@echo "Docker images built successfully!"
	@echo ""
	@echo "To push the images, run the following commands:"
	@echo ""
	@echo "docker push ghcr.io/minuk-dev/opampcommander:$(TAG)-amd64"
	@echo "docker push ghcr.io/minuk-dev/opampcommander:$(TAG)-arm64"
	@echo ""
	@echo "To create and push the manifest:"
	@echo ""
	@echo "docker manifest create ghcr.io/minuk-dev/opampcommander:$(TAG) \\"
	@echo "  ghcr.io/minuk-dev/opampcommander:$(TAG)-amd64 \\"
	@echo "  ghcr.io/minuk-dev/opampcommander:$(TAG)-arm64"
	@echo ""
	@echo "docker manifest push ghcr.io/minuk-dev/opampcommander:$(TAG)" 
