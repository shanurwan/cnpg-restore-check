CONTROLLER_GEN ?= go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.23.0
HELM ?= helm
PROMTOOL ?= promtool
IMG ?= ghcr.io/shanurwan/cnpg-restore-check:dev
CHART := charts/cnpg-restore-check
KIND_CLUSTER ?= e2e
CERT_MANAGER_VERSION ?= v1.21.3
CNPG_VERSION ?= 1.30.3
PLUGIN_VERSION ?= v0.16.0

.PHONY: all
all: generate manifests test

.PHONY: generate
generate: ## Generate deepcopy code.
	$(CONTROLLER_GEN) object paths=./api/...

.PHONY: manifests
manifests: ## Generate the CRD and RBAC rules, and copy them into the chart.
	$(CONTROLLER_GEN) crd rbac:roleName=cnpg-restore-check paths=./... output:crd:dir=config/crd output:rbac:dir=config/rbac
	cp config/crd/*.yaml $(CHART)/crds/
	sed -n '/^rules:/,$$p' config/rbac/role.yaml | tail -n +2 > $(CHART)/files/rules.yaml

.PHONY: test
test: ## Unit tests.
	go test -race ./...

.PHONY: test-alerts
test-alerts: ## Check and unit test the Prometheus rules.
	$(PROMTOOL) check rules $(CHART)/files/alerts.yaml
	$(PROMTOOL) test rules test/alerts/alerts_test.yaml

.PHONY: lint-chart
lint-chart:
	$(HELM) lint $(CHART)
	$(HELM) template x $(CHART) --set metrics.serviceMonitor.enabled=true --set prometheusRule.enabled=true --set leaderElection.enabled=true > /dev/null

.PHONY: install-yaml
install-yaml: ## Render a plain install manifest (CRD, RBAC, Deployment) to dist/install.yaml.
	mkdir -p dist
	echo 'apiVersion: v1' > dist/install.yaml
	echo 'kind: Namespace' >> dist/install.yaml
	echo 'metadata:' >> dist/install.yaml
	echo '  name: cnpg-restore-check' >> dist/install.yaml
	cat $(CHART)/crds/*.yaml >> dist/install.yaml
	echo '---' >> dist/install.yaml
	$(HELM) template cnpg-restore-check $(CHART) --namespace cnpg-restore-check >> dist/install.yaml

.PHONY: docker-build
docker-build:
	docker build -t $(IMG) .

.PHONY: e2e-cluster
e2e-cluster: ## Create the local kind cluster if it does not exist.
	@docker info >/dev/null 2>&1 || { echo "error: Docker daemon is not running" >&2; exit 1; }
	@kind get clusters 2>/dev/null | grep -qx "$(KIND_CLUSTER)" || kind create cluster --name "$(KIND_CLUSTER)"
	kind export kubeconfig --name "$(KIND_CLUSTER)"

.PHONY: e2e-deps
e2e-deps: ## Install cert-manager, CloudNativePG, and plugin-barman-cloud into the current cluster.
	kubectl apply -f https://github.com/cert-manager/cert-manager/releases/download/$(CERT_MANAGER_VERSION)/cert-manager.yaml
	kubectl -n cert-manager rollout status deploy --timeout=5m
	kubectl apply --server-side -f https://github.com/cloudnative-pg/cloudnative-pg/releases/download/v$(CNPG_VERSION)/cnpg-$(CNPG_VERSION).yaml
	kubectl -n cnpg-system rollout status deploy/cnpg-controller-manager --timeout=5m
	kubectl apply -f https://github.com/cloudnative-pg/plugin-barman-cloud/releases/download/$(PLUGIN_VERSION)/manifest.yaml
	kubectl -n cnpg-system rollout status deploy/barman-cloud --timeout=5m

.PHONY: e2e-deploy
e2e-deploy: ## Build, load into kind, and deploy the controller image for e2e tests.
	docker build -t cnpg-restore-check:e2e .
	kind load docker-image cnpg-restore-check:e2e --name "$(KIND_CLUSTER)"
	kubectl apply --server-side --force-conflicts -f $(CHART)/crds/
	kubectl wait --for=condition=Established -f $(CHART)/crds/ --timeout=60s
	$(HELM) upgrade --install cnpg-restore-check $(CHART) \
		-n cnpg-restore-check --create-namespace \
		--skip-crds \
		--set image.repository=cnpg-restore-check \
		--set image.tag=e2e \
		--set image.pullPolicy=Never \
		--wait
	kubectl -n cnpg-restore-check rollout restart deploy/cnpg-restore-check
	kubectl -n cnpg-restore-check rollout status deploy/cnpg-restore-check --timeout=2m

.PHONY: e2e-setup
e2e-setup: e2e-cluster e2e-deps e2e-deploy ## Provision the local kind cluster, dependencies, and controller for e2e tests.

.PHONY: e2e
e2e: ## End-to-end tests against the current kubectl context (see test/e2e/README.md).
	go test -tags e2e -count=1 -timeout 60m -v ./test/e2e/...
