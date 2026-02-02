# Sistema de Segmentação de Usuários

Sistema de alta performance para processamento de dados CSV e API de consulta de segmentação de usuários.

## Visão Geral

O sistema é composto por três componentes principais:

- **API Server**: Servidor HTTP para consulta de dados de segmentação.
- **CSV Importer**: Ferramenta de importação em lote de arquivos CSV.
- **Data Generator**: Gerador de dados CSV para testes.

## Tecnologias

- **Go 1.25.6** - Linguagem principal
- **PostgreSQL 16** - Banco de dados
- **Redis** - Cache de segmentações
- **Flipt** - Feature flags
- **OpenTelemetry** - Observabilidade (métricas, traces, logs)
- **failsafe-go** - Resiliência (retry, circuit breaker)
- **Docker** - Containerização
- **sqlc** - Geração de código SQL type-safe
- **k6** - Load testing
- **d2** - Diagramas como código (C4 Model)
- **oats** - Testes de API
- **tern** - Migrations para PostgreSQL

## Início Rápido

### Pré-requisitos

- Go 1.25+
- Docker e Docker Compose
- [Mise](https://mise.jdx.dev/) (task runner)

### Instalando o Mise

```bash
# macOS (Homebrew)
brew install mise

# Linux / macOS (curl)
curl https://mise.run | sh

# Após instalar, ative o mise no seu shell:
echo 'eval "$(mise activate bash)"' >> ~/.bashrc   # bash
echo 'eval "$(mise activate zsh)"' >> ~/.zshrc     # zsh
```

Para mais opções de instalação, consulte a [documentação oficial](https://mise.jdx.dev/getting-started.html).

### Instalação

```bash
# Clonar o repositório
git clone <repo-url>
cd memed

# Init mise
mise trust 
mise install

# Iniciar PostgreSQL e executar migrações
mise run docker:up

# Importar dados de teste
mise run import

# Iniciar o servidor API
mise run run
```

O servidor estará disponível em `http://localhost:8080`.

### Comandos Disponíveis

| Comando | Descrição |
|---------|-----------|
| `mise run docker:up` | Inicia PostgreSQL + executa migrações |
| `mise run docker:down` | Para todos os serviços |
| `mise run docker:reset` | Limpa e reinicializa o banco |
| `mise run migrate` | Executa migrações SQL |
| `mise run migrate:status` | Mostra status das migrações |
| `mise run gen` | Gera código a partir do SQL |
| `mise run run` | Inicia o servidor API |
| `mise run import` | Executa o importador CSV |
| `mise run test` | Executa os testes |
| `mise run lint` | Executa golangci-lint |
| `mise run build` | Compila os binários |
| `mise run coverage` | Relatório de cobertura de testes |
| `mise run k6` | Executa testes de carga |
| `mise run grafana` | Abre o dashboard Grafana |
| `mise run d2` | Renderiza diagramas C4 para SVG |
| `mise run seed:1m` | Reset + seed com 1M linhas |
| `mise run seed:10m` | Reset + seed com 10M linhas |

## Endpoints da API

| Método | Rota | Descrição |
|--------|------|-----------|
| GET | `/users/{user_id}/segmentations` | Consulta segmentações paginadas |
| GET | `/health` | Health check básico |
| GET | `/health/live` | Probe de liveness |
| GET | `/health/ready` | Probe de readiness |

### Exemplo de Requisição

```bash
# Buscar segmentações do usuário 1
curl http://localhost:8080/users/1/segmentations?limit=50

# Paginação com cursor
curl http://localhost:8080/users/1/segmentations?limit=50&cursor=<uuid>
```

### Exemplo de Resposta

```json
{
  "user_id": 1,
  "specialties": [{"id": "...", "name": "...", "data": {...}}],
  "drugs": [{"id": "...", "name": "...", "data": {...}}],
  "patients": [{"id": "...", "name": "...", "data": {...}}],
  "next_cursor": "550e8400-e29b-41d4-a716-446655440000"
}
```

## Estrutura do Projeto

```
memed/
├── cmd/                           # Entry points
│   ├── api/                       # Servidor REST
│   ├── importer/                  # Importador CSV
│   └── generate/                  # Gerador de dados de teste
├── internal/                      # Lógica de negócio
│   ├── app/
│   │   ├── api/                   # Aplicação API
│   │   │   ├── config/            # Configuração do servidor
│   │   │   ├── middleware/        # Middlewares HTTP
│   │   │   ├── v1/                # Handlers v1
│   │   │   ├── version/           # Versionamento de API
│   │   │   └── flipt/             # Cliente Flipt
│   │   └── importer/              # Aplicação de importação
│   │       └── config/            # Configuração do importador
│   ├── domain/                    # Domínio
│   │   ├── entities/              # Entidades
│   │   ├── segmentation/          # Caso de uso
│   │   └── vos/                   # Value objects
│   ├── gateways/                  # Gateways externos
│   │   ├── cache/                 # Cache Redis
│   │   └── pg/                    # PostgreSQL (sqlc, migrações)
│   └── extensions/otel/           # OpenTelemetry
├── docs/                          # Documentação
├── k6/                            # Testes de carga
└── bin/                           # Binários compilados
```

## Documentação

- [Documentação da API](docs/api.md)
- [Runbook de Operações](docs/runbook.md)
- [Arquitetura](docs/arquitetura.md)
- [Diagrama C4 - Contexto](docs/c4-context.d2) - Visão de alto nível do sistema
- [Diagrama C4 - Containers](docs/c4-container.d2) - Componentes internos e interações
- [Tuning PostgreSQL](docs/postgresql-production-tuning.md)

## Testes

### Testes Unitários

```bash
mise run test          # Go unit tests
mise run lint          # Linter
```

### Testes de Carga (k6)

```bash
# Quick smoke test (10s)
mise run k6:quick

# Full load test workflow (seed data + run all tests)
mise run verify:load:full

# Or step by step:
mise run seed:1m       # Import 1M rows
mise run k6:load       # Run load test
mise run grafana:k6    # View dashboard
```

### Testes de Observabilidade (OATS)

```bash
# One command: stops API → runs OATS → restarts API
mise run verify:oats
```

### Testes Completos

```bash
# Everything: unit tests + smoke test + OATS
mise run verify:all

# CI workflow: lint + unit tests + smoke
mise run verify:ci
```

Veja [k6/README.md](k6/README.md) para mais detalhes sobre testes de carga.

## Metas de Performance (SLAs)

| Métrica | Meta |
|---------|------|
| Latência (p95) | < 500ms |
| Latência (p99) | < 1 segundo |
| Taxa de erro | < 1% |

## Docker

### Build

```bash
# Build das imagens
docker build --target api -t memed-api .
docker build --target importer -t memed-importer .
```

### Produção

```bash
# Usar docker-compose de produção
docker-compose -f docker-compose.prod.yml up -d
```

## Configuração

A configuração é feita via variáveis de ambiente:

### Banco de Dados

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `DATABASE_URL` | - | String de conexão PostgreSQL |
| `DB_MAX_CONNS` | `25` | Máximo de conexões no pool |
| `DB_MIN_CONNS` | `5` | Mínimo de conexões no pool |

### Servidor

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `SERVER_HOST` | `0.0.0.0` | Host do servidor |
| `SERVER_PORT` | `8080` | Porta do servidor |
| `SERVER_REQUEST_TIMEOUT` | `25s` | Timeout de requisição |
| `SERVER_PROFILING_ENABLED` | `false` | Habilitar endpoints pprof (ver aviso de segurança abaixo) |

> **⚠️ Aviso de Segurança pprof**: Os endpoints `/debug/pprof/*` expõem informações sensíveis sobre o runtime da aplicação, incluindo stack traces, alocações de memória e perfis de CPU. **Nunca habilite em produção exposta à internet.** Se necessário em produção, proteja com:
> - Rede privada/VPN
> - Autenticação básica via proxy reverso
> - Firewall restringindo acesso a IPs confiáveis

### Paginação

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `PAGINATION_DEFAULT_LIMIT` | `100` | Limite padrão por página |
| `PAGINATION_MAX_LIMIT` | `2000` | Limite máximo por página |

### Resiliência

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `QUERY_TIMEOUT` | `5s` | Timeout de query |
| `MAX_RETRIES` | `3` | Máximo de retries |
| `CIRCUIT_THRESHOLD` | `5` | Falhas para abrir circuito |
| `RATE_LIMIT_RPS` | `2000` | Requisições por segundo |
| `RATE_LIMIT_BURST` | `100` | Burst permitido |

### Feature Flags (Flipt)

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `FLIPT_ENABLED` | `false` | Habilitar Flipt |
| `FLIPT_ADDR` | `http://localhost:8081` | Endereço do Flipt |

### Cache (Redis)

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `REDIS_ENABLED` | `false` | Habilitar cache Redis |
| `REDIS_ADDR` | `localhost:6379` | Endereço do Redis |
| `REDIS_TTL` | `5m` | TTL do cache |

### Observabilidade (OpenTelemetry)

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `OTEL_ENABLED` | `false` | Habilitar OpenTelemetry |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `localhost:4318` | Endpoint OTLP |

### Importador

| Variável | Padrão | Descrição |
|----------|--------|-----------|
| `CSV_PATH` | - | Caminho do arquivo CSV |
| `BATCH_SIZE` | `10000` | Tamanho do lote de importação |
| `STRICT_MODE` | `false` | Falhar no primeiro erro de parse |

## Licença

Projeto desenvolvido como avaliação técnica.
