# Testes de integração contra o Midaz real

Estes testes rodam contra um **Midaz v3.4.8 real** (onboarding + transaction),
não contra mocks. Eles existem porque os mocks dos testes unitários foram
escritos a partir de suposições e deixaram passar erros reais (alias com `/`,
criação de `@external/`, `send.value` em centavos com `scale`, filtro
`?alias=` que o Midaz ignora).

## Como rodar

```bash
scripts/midaz-up.sh                                   # sobe o Midaz a partir de ../midaz (sem alterá-lo)
go test -tags integration -count=1 -v ./test/integration/...
scripts/midaz-down.sh                                 # derruba e apaga os volumes
```

Requisitos: Docker com compose v2 e Go (o toolchain baixa o Go 1.25 que o
Midaz exige). Variáveis opcionais: `MIDAZ_DIR`, `WORK_DIR`,
`MIDAZ_ONBOARDING_URL` (padrão `http://localhost:3000`) e
`MIDAZ_TRANSACTION_URL` (padrão `http://localhost:3001`).

Sem a build tag `integration` nada disso compila, então `go test ./...`
continua rodando só os testes unitários.

## O que é testado

- `contract_test.go`: o contrato do próprio Midaz via HTTP cru (regras de
  alias, `@external/BRL` automática, subcontas com `parentAccountId`,
  pendente/commit/cancel, `X-Idempotency`, liquidação N:1).
- `client_test.go`: o client Midaz **do plugin** contra o Midaz real, no
  padrão novo (`@external/BRL` única, `_` nos aliases). Falha aqui é bug no
  client, não no teste.

Cada teste cria a própria organização, ledger e asset BRL, então dá para
rodar de novo sem limpar nada.

## lib-auth

O Midaz v3.4.8 depende de `github.com/LerianStudio/lib-auth/v2 v2.3.0`, que
não está mais disponível no proxy público do Go. Quando não dá para baixar, o
`midaz-up.sh` usa um stub sem efeito (`scripts/midaz-stack/libauth-stub`) numa
**cópia** do Midaz. Nos testes a autenticação fica desligada
(`PLUGIN_AUTH_ENABLED=false`), então o comportamento do Midaz não muda.
