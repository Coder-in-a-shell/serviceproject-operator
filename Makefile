IMG ?= ghcr.io/coder-in-a-shell/serviceproject-operator:latest
KUBECTL ?= kubectl

.PHONY: all
all: build

.PHONY: tidy
tidy: ## Sync go.mod/go.sum with the source tree.
	go mod tidy

.PHONY: fmt
fmt: ## Format Go source.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet.
	go vet ./...

.PHONY: build
build: ## Build the manager binary.
	CGO_ENABLED=0 go build -o bin/manager .

.PHONY: run
run: ## Run the manager against the cluster in your current kubeconfig context.
	go run .

.PHONY: test
test: vet ## Run unit tests (fake client + fake Helm backend; no cluster required).
	go test ./... -count=1

.PHONY: docker-build
docker-build: ## Build the manager container image.
	docker build -t $(IMG) .

.PHONY: docker-push
docker-push: ## Push the manager container image.
	docker push $(IMG)

.PHONY: install
install: ## Install the CRD into the cluster in your current kubeconfig context.
	$(KUBECTL) apply -f deploy/crd.yaml

.PHONY: uninstall
uninstall: ## Remove the CRD (and, transitively, all ServiceProjects) from the cluster.
	$(KUBECTL) delete -f deploy/crd.yaml --ignore-not-found

.PHONY: deploy
deploy: install ## Deploy the operator (RBAC + Deployment) to the cluster.
	$(KUBECTL) apply -f deploy/rbac.yaml
	$(KUBECTL) apply -f deploy/deployment.yaml

.PHONY: undeploy
undeploy: ## Remove the operator Deployment/RBAC from the cluster.
	$(KUBECTL) delete -f deploy/deployment.yaml --ignore-not-found
	$(KUBECTL) delete -f deploy/rbac.yaml --ignore-not-found

.PHONY: sample
sample: ## Apply the sample ServiceProjects.
	$(KUBECTL) apply -f config/samples/serviceproject.yaml

.PHONY: clean
clean:
	rm -rf bin
