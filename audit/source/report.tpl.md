# Auditoria técnica: Virtax Declarative

27/12/2026 · commit `e610fb6` · referência: Virtax v0.1.21 (`defc4b8`) · Windows amd64, Go 1.27.5, OpenTofu 1.13.13, Terraform 1.14.6

## Veredito: APROVADO COM CORREÇÕES

| Escopo | Resultado |
|---|---|
| Código e testes locais | **Aprovado com correções.** F-01, F-02 e F-03 devem ser corrigidos antes de qualquer execução real. |
| Infraestrutura Virtax real | **Não validado.** Nenhum cluster foi contatado, nem pelo projeto nem por esta auditoria. |
| Roteiro de validação real (`scripts/verify.py`) | **Reprovado até corrigir V-01, V-02 e V-03.** Hoje ele pode declarar sucesso sem comprovar limpeza nem isolamento. |

A base é boa: contratos oficiais corretos, chave protegida, propriedade verificada antes de cada mutação e nenhuma mutação durante o plano. O problema central é o que acontece quando a criação não termina perfeitamente: o provider esquece um objeto que existe no servidor.

Total: @@COUNT@@.

| ID | Severidade | Problema | Base |
|---|---|---|---|
@@ROWS@@

## O que foi confirmado como correto

- **Contratos:** os bindings regenerados com `protoc` são idênticos aos versionados. Os `.proto` vêm da tag oficial v0.1.21.
- **Suíte existente:** `go vet`, `go mod verify` e `go test` passam. O teste de CLI passa em OpenTofu (27,7 s) e Terraform (33,5 s).
- **Ciclo assíncrono sem falhas:** criação, idempotência, renomeação sem cascata e destroy sem sobras passam contra o simulador da auditoria (`TestP01`).
- **Recursos alheios:** import de disco sem os labels ou congelado é recusado, e o disco alheio fica intacto (`TestP02`).
- **Credencial:** a chave não aparece em log TRACE nem no estado (`TestP03`). TLS 1.2 ou superior com verificação do nome. Nenhum segredo encontrado no repositório.
- **Licenças:** os protos usados são Apache-2.0 segundo o REUSE.toml oficial. `THIRD_PARTY.txt` cobre todos os módulos ligados aos binários.
- **Binários:** ambos em `bin/` foram compilados de `e610fb6`, sem modificações locais.

## Achados

@@BODY@@
## Observações não reproduzidas

São riscos deduzidos da leitura do código, sem severidade atribuída:

- `CreateLock` fica preso durante todo o RPC. Uma criação travada atrasa as demais até o timeout.
- Get e List respondem com a cópia local do nó. Após uma reconexão a um seguidor atrasado, um objeto recente pode parecer ausente e sair do estado.
- O cliente gRPC não configura keepalive. Uma conexão morta só é percebida pelo timeout da operação.

## Método e limites

- A semântica do servidor foi lida no código oficial (`cluster/src/apply.rs`, `control/bin/src`, `client/src`) e reproduzida em um simulador gRPC próprio, [double.go](double/double.go), com falhas configuráveis. **Ele é uma interpretação do código, não o Virtax real.**
- Os testes `TestF*` descrevem o comportamento desejado: falham no commit auditado e servem de regressão após a correção. 12 falham e 3 controles `TestP*` passam, com resultado igual nos dois CLIs.
- Os avisos de dependência vêm do OSV. `govulncheck` não foi executado, portanto a alcançabilidade não foi provada.
- Não foram testados: Linux em execução, TLS remoto, permissões reais, tempos reais e o guest.
- A implementação não foi alterada. Tudo o que foi criado está em `audit/`, e os arquivos Go exigem `-tags audit`.

## Evidências

| Arquivo | Conteúdo |
|---|---|
| [repro-tofu.log](evidence/repro-tofu.log), [repro-terraform.log](evidence/repro-terraform.log) | Testes de reprodução nos dois CLIs |
| [existing-tofu.log](evidence/existing-tofu.log), [existing-terraform.log](evidence/existing-terraform.log) | Teste de CLI original do projeto |
| `evidence/livesim-*.log` | `verify.py` em 7 cenários simulados; a última linha traz o resultado e o que sobrou no servidor |
| `evidence/livesim-proposed-*.log` | Os mesmos cenários com as checagens propostas: os 4 falsos positivos passam a ser detectados |
| [osv.json](evidence/osv.json), [osv-linked.json](evidence/osv-linked.json) | Avisos de segurança e símbolos presentes no binário |

Os caminhos locais nos logs foram trocados por `%TEMP%`. Para repetir (PowerShell, na raiz do projeto, com tofu, terraform e Go no PATH):

```powershell
$env:AUDIT_CLI = "tofu"; go test -tags audit -count=1 -v ./audit/repro
```

```powershell
python audit/livesim/run.py leaked-disks
```

## Ordem recomendada

1. F-01, F-02 e F-03, usando os testes `TestF*` como critério de aceite.
2. V-01 a V-06 em `verify.py`, conforme [LIVE-VALIDATION-REVIEW.md](LIVE-VALIDATION-REVIEW.md), e repetir os cenários simulados.
3. F-04 a F-07 e F-09; atualizar dependências (F-13).
4. Só então autorizar uma execução real, em cluster dedicado e com teto de gasto.
5. Distribuição (F-12), antes de submeter ao hackathon.
