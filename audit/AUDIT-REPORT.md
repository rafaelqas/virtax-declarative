# Auditoria técnica: Virtax Declarative

27/12/2026 · commit `e610fb6` · referência: Virtax v0.1.21 (`defc4b8`) · Windows amd64, Go 1.27.5, OpenTofu 1.13.13, Terraform 1.14.6

## Veredito: APROVADO COM CORREÇÕES

| Escopo | Resultado |
|---|---|
| Código e testes locais | **Aprovado com correções.** F-01, F-02 e F-03 devem ser corrigidos antes de qualquer execução real. |
| Infraestrutura Virtax real | **Não validado.** Nenhum cluster foi contatado, nem pelo projeto nem por esta auditoria. |
| Roteiro de validação real (`scripts/verify.py`) | **Reprovado até corrigir V-01, V-02 e V-03.** Hoje ele pode declarar sucesso sem comprovar limpeza nem isolamento. |

A base é boa: contratos oficiais corretos, chave protegida, propriedade verificada antes de cada mutação e nenhuma mutação durante o plano. O problema central é o que acontece quando a criação não termina perfeitamente: o provider esquece um objeto que existe no servidor.

Total: 2 BLOCKER, 4 HIGH, 11 MEDIUM, 4 LOW.

| ID | Severidade | Problema | Base |
|---|---|---|---|
| F-01 | BLOCKER | Create descarta do estado um objeto que já existe no servidor | reproduzido |
| V-01 | BLOCKER | A limpeza é declarada comprovada só porque o estado local ficou vazio | reproduzido |
| F-02 | HIGH | `max_memory_bytes` fora do passo de 128 MiB quebra o apply e planeja substituir a máquina | reproduzido |
| F-03 | HIGH | Importar um fork ou Point planeja destruí-lo | reproduzido |
| V-02 | HIGH | O isolamento entre origem e fork nunca é testado | reproduzido |
| V-03 | HIGH | Preservação do estado diante de falhas não é exercitada | análise do código |
| F-04 | MEDIUM | Destroy nunca termina para máquina em worker morto | reproduzido |
| F-05 | MEDIUM | `create_before_destroy` é impossível | reproduzido |
| F-06 | MEDIUM | Reconciliação faz um único List e `NoLeader` vira resultado desconhecido | reproduzido |
| F-07 | MEDIUM | Diagnósticos seguros, mas sem informação para agir | reproduzido |
| F-09 | MEDIUM | Máquina parada fora do provider não aparece como drift | reproduzido |
| F-10 | MEDIUM | API por IP privado ou nome interno não é aceita | confirmado por teste existente |
| F-11 | MEDIUM | O servidor simulado é mais permissivo que o Virtax real e esconde os defeitos acima | confirmado por comparação |
| F-12 | MEDIUM | Não há caminho de instalação para um usuário | confirmado por inspeção |
| V-04 | MEDIUM | Import real cobre só a rede | análise do código |
| V-05 | MEDIUM | Drift, reparo e crescimento são conferidos pelo próprio provider, não pelo servidor | análise do código |
| V-06 | MEDIUM | A sentinela é opcional, de um tipo só, e apenas sua existência é checada | reproduzido |
| V-07 | LOW | Falhas não ficam registradas na evidência | análise do código |
| F-08 | LOW | Limites do servidor não são validados no plano | reproduzido |
| F-13 | LOW | Dependências com avisos de segurança já corrigidos | confirmado (OSV) |
| F-14 | LOW | NotFound sem detalhe tipado remove o recurso do estado | confirmado por teste existente |

## O que foi confirmado como correto

- **Contratos:** os bindings regenerados com `protoc` são idênticos aos versionados. Os `.proto` vêm da tag oficial v0.1.21.
- **Suíte existente:** `go vet`, `go mod verify` e `go test` passam. O teste de CLI passa em OpenTofu (27,7 s) e Terraform (33,5 s).
- **Ciclo assíncrono sem falhas:** criação, idempotência, renomeação sem cascata e destroy sem sobras passam contra o simulador da auditoria (`TestP01`).
- **Recursos alheios:** import de disco sem os labels ou congelado é recusado, e o disco alheio fica intacto (`TestP02`).
- **Credencial:** a chave não aparece em log TRACE nem no estado (`TestP03`). TLS 1.2 ou superior com verificação do nome. Nenhum segredo encontrado no repositório.
- **Licenças:** os protos usados são Apache-2.0 segundo o REUSE.toml oficial. `THIRD_PARTY.txt` cobre todos os módulos ligados aos binários.
- **Binários:** ambos em `bin/` foram compilados de `e610fb6`, sem modificações locais.

## Achados

### F-01 · BLOCKER · Create descarta do estado um objeto que já existe no servidor

- **Local:** [internal/resources/lifecycle.go:189-203](../internal/resources/lifecycle.go#L189-L203), [internal/resources/api.go:246-283](../internal/resources/api.go#L246-L283)
- **Evidência (reproduzido):** O Virtax aceita a criação e só depois a conclui. Se o polling falha, `Create` retorna erro sem gravar nem o ID. Três gatilhos reproduzidos nos dois CLIs: imagem inexistente (`Disk.failed`), uma única resposta `Unavailable` durante o polling e estouro de `timeout`. Nos três o servidor fica com 1 objeto e `state list` fica vazio. Pelo mesmo caminho de código, um Ctrl-C (contexto cancelado) deve ter o mesmo efeito; isso não foi executado.
- **Impacto:** Um simples erro no nome da imagem gera um recurso órfão. Corrigir o HCL não converge (`resource_key already present`), e `destroy` termina com exit 0 deixando o recurso consumindo capacidade. A saída documentada (import) obriga a remover `image`/`copy_from` do HCL. Em uma execução real, isso consome créditos sem aviso.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF01 ./audit/repro`
- **Correção:** Logo após `createOnce`, gravar em `resp.State` um estado parcial com `id`, `creation_id`, `resource_key` e os demais campos conhecidos (computados pendentes como null). Em erro, manter esse estado: o CLI marca o recurso como tainted e a próxima execução o substitui ou destrói. Em `wait`, tolerar `Unavailable` até o deadline, com backoff, e falhar de imediato só em erro definitivo.

### V-01 · BLOCKER · A limpeza é declarada comprovada só porque o estado local ficou vazio

- **Local:** [scripts/verify.py:141-145](../scripts/verify.py#L141-L145)
- **Evidência (reproduzido):** O único critério é `not tofu state list`. No cenário `leaked-disks`, o servidor responde sucesso a `Disk.Remove`, mas mantém os discos: `verify.py` termina em `live validation complete`.
- **Impacto:** O roteiro pode publicar uma prova falsa de limpeza e deixar recursos cobrados no cluster. Combinado com F-01, um órfão também passa despercebido.
- **Reprodução:** python audit/livesim/run.py leaked-disks
- **Correção:** Inventariar o servidor antes e depois com `vx --json {network,disk,machine,point} list` e exigir conjuntos de IDs iguais. Não filtrar só por `stack_id`: os discos congelados de um Point nascem sem labels (`Described::default()` em `capture`, cluster/src/apply.rs).

### F-02 · HIGH · `max_memory_bytes` fora do passo de 128 MiB quebra o apply e planeja substituir a máquina

- **Local:** [internal/resources/api.go:94-104](../internal/resources/api.go#L94-L104), [internal/resources/api.go:214](../internal/resources/api.go#L214), [internal/resources/schema.go:206-212](../internal/resources/schema.go#L206-L212)
- **Evidência (reproduzido):** O servidor arredonda o máximo para baixo (`stepped`, cluster/src/apply.rs, STEP = 128 MiB). O provider grava o valor arredondado, e o CLI acusa `Provider produced inconsistent result after apply` (1600000000 virou 1476395008). O plano seguinte é `[delete create]`.
- **Impacto:** Uma configuração válida não converge: o apply falha e o seguinte destrói e recria a máquina, que volta a falhar pelo mesmo motivo (a repetição é dedução do código; medimos o primeiro apply e o plano seguinte). Perde-se o estado de execução, que é o valor central do produto.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF02 ./audit/repro`
- **Correção:** Validar no plano que `(max_memory_bytes - memory_bytes)` é múltiplo de 134217728, considerando o padrão de 1 GiB, e sugerir o valor válido mais próximo. Aplicar a mesma regra a `memory_bytes` em redimensionamentos.

### F-03 · HIGH · Importar um fork ou Point planeja destruí-lo

- **Local:** [internal/resources/schema.go:131](../internal/resources/schema.go#L131), [internal/resources/schema.go:142](../internal/resources/schema.go#L142), [internal/resources/schema.go:268-278](../internal/resources/schema.go#L268-L278)
- **Evidência (reproduzido):** `point_id` e `revision` não são recuperáveis no import e ficam null. Como têm `RequiresReplace`, manter o HCL original gera `[delete create]` tanto na máquina fork quanto no Point. O disco tem proteção para esse caso (`Imported disk has unknown origin`); máquina e Point não têm.
- **Impacto:** O próprio provider manda usar `tofu import` após um erro. Seguir a orientação com o HCL original e aplicar destrói o processo em memória. docs/resources.md pede para omitir esses campos no import, mas nada no código impede o erro.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF03 ./audit/repro`
- **Correção:** Substituir `RequiresReplace` por um modificador que não exija troca quando o valor anterior é null por import e adote o valor do HCL no estado. No mínimo, bloquear com erro, como já é feito para discos.

### V-02 · HIGH · O isolamento entre origem e fork nunca é testado

- **Local:** [scripts/verify.py:116-125](../scripts/verify.py#L116-L125)
- **Evidência (reproduzido):** O script grava na origem antes da captura e lê no fork. Não há escrita divergente depois do fork. Nos cenários `shared-memory` (origem e fork compartilham memória) e `dead-source` (a origem morre no fork), o resultado é PASS.
- **Impacto:** A principal afirmação da demonstração, dois processos independentes, ficaria sem evidência.
- **Reprodução:** python audit/livesim/run.py shared-memory  e  python audit/livesim/run.py dead-source
- **Correção:** Depois do fork: gravar valores diferentes na mesma chave em cada lado, ler ambos, conferir que nenhum vazou, que a origem segue com o mesmo `run_id` e que os endereços e discos de boot são distintos. Repetir com um arquivo no disco.

### V-03 · HIGH · Preservação do estado diante de falhas não é exercitada

- **Local:** [scripts/verify.py:139-142](../scripts/verify.py#L139-L142)
- **Evidência (análise do código):** A única falha provocada é o encolhimento rejeitado, e o estado não é comparado depois. Não há teste com credencial inválida, API indisponível ou apply interrompido.
- **Impacto:** Um requisito explícito fica sem cobertura real, justamente onde F-01 falha.
- **Reprodução:** Leitura do fluxo; nenhum `state pull` existe no script.
- **Correção:** Comparar o hash de `tofu state pull` antes e depois de: encolhimento rejeitado, plano com chave inválida e plano com `VIRTAX_API` inalcançável. Incluir uma imagem inexistente e exigir que o objeto siga rastreado.

### F-04 · MEDIUM · Destroy nunca termina para máquina em worker morto

- **Local:** [internal/resources/lifecycle.go:297-307](../internal/resources/lifecycle.go#L297-L307)
- **Evidência (reproduzido):** O provider espera `Phase == STOPPED` antes de chamar `Remove`. O servidor dispensa essa confirmação quando o worker morreu (`remove_machine`/`worker_gone`, com teste upstream `a_machine_whose_worker_is_dead_is_removed_without_waiting_for_it`). Na reprodução, `Remove` foi chamado 0 vezes.
- **Impacto:** Após perda de um host, a stack não pode ser destruída pelo provider.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF04 ./audit/repro`
- **Correção:** Após `Stop`, tentar `Remove` e repetir enquanto a resposta for `FailedPrecondition/WrongPhase`, até o deadline. O servidor é a autoridade sobre quando a remoção é segura.

### F-05 · MEDIUM · `create_before_destroy` é impossível

- **Local:** [internal/resources/lifecycle.go:148-154](../internal/resources/lifecycle.go#L148-L154)
- **Evidência (reproduzido):** A checagem prévia bloqueia qualquer objeto com o mesmo `resource_key`, inclusive o que está sendo substituído.
- **Impacto:** Um recurso padrão do Terraform falha no meio do apply, sem estar documentado. Não há troca sem indisponibilidade.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF05 ./audit/repro`
- **Correção:** Bloquear apenas quando o `creation_id` encontrado não puder ser explicado, ou gerar a chave efetiva por tentativa. Se a limitação ficar, documentá-la e citá-la na mensagem de erro.

### F-06 · MEDIUM · Reconciliação faz um único List e `NoLeader` vira resultado desconhecido

- **Local:** [internal/resources/lifecycle.go:135-141](../internal/resources/lifecycle.go#L135-L141), [internal/resources/lifecycle.go:169-173](../internal/resources/lifecycle.go#L169-L173)
- **Evidência (reproduzido):** Com a confirmação 1 s depois da resposta perdida, o provider desistiu em cerca de 0,6 s tendo 20 s de orçamento. `NoLeader`, recusa tipada em que nada foi proposto, recebe a mesma mensagem de resultado incerto. O List único é documentado, o abandono precoce não. O cliente oficial repete `NoLeader` por até 10 s (client/src/wait.rs).
- **Impacto:** Uma eleição de líder curta derruba o apply e exige inspeção manual sem necessidade. O bloqueio contra duplicatas funciona, então não há criação dupla nesse caso.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF06 ./audit/repro`
- **Correção:** Repetir o List com backoff dentro da janela reservada. Gerar também os bindings de `cluster/nodes.proto` (hoje ausentes) e repetir com segurança só quando o detalhe for `virtax.cluster.NoLeader`.

### F-07 · MEDIUM · Diagnósticos seguros, mas sem informação para agir

- **Local:** [internal/resources/lifecycle.go:28-50](../internal/resources/lifecycle.go#L28-L50), [internal/resources/api.go:255-271](../internal/resources/api.go#L255-L271)
- **Evidência (reproduzido):** Falta de capacidade (`NoRoom`) aparece como `ResourceExhausted: inspect the object`. Passo de memória inválido (`NotAStep`) aparece como `check names, sizes, source`. Falha de imagem não diz que foi a imagem.
- **Impacto:** O usuário precisa do `vx` para entender erros comuns, o que prejudica a adoção.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF07 ./audit/repro`
- **Correção:** Manter a omissão de textos livres e mapear os detalhes tipados do protocolo para mensagens próprias (`NoRoom`, `NotAStep`, `OverMost`, `RangeTaken`, `Mismatch`, `DiskInUse`). São tipos conhecidos, sem conteúdo sensível.

### F-09 · MEDIUM · Máquina parada fora do provider não aparece como drift

- **Local:** [internal/resources/schema.go:138](../internal/resources/schema.go#L138), [internal/resources/api.go:215](../internal/resources/api.go#L215)
- **Evidência (reproduzido):** `phase` é só computado. Com a máquina parada no servidor, `plan -detailed-exitcode` responde 0.
- **Impacto:** O pipeline informa que está tudo certo com a carga fora do ar. docs/resources.md diz que mudanças de energia ficam fora do ciclo do recurso, sem avisar que o plano sai limpo.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF09 ./audit/repro`
- **Correção:** Adicionar `desired_state` (running/stopped) opcional, ou ao menos emitir um warning no Read quando `phase` não for RUNNING.

### F-10 · MEDIUM · API por IP privado ou nome interno não é aceita

- **Local:** [internal/client/client.go:38-54](../internal/client/client.go#L38-L54), internal/client/client_test.go (TestEndpoints)
- **Evidência (confirmado por teste existente):** `vx` e os SDKs aceitam também nome DNS interno ou IP na porta 7400 (client/src/name.rs, `Api::Own`), com busca do líder. O provider aceita só `https://` ou loopback. O bloco `[cluster.api]`, que cria o endpoint https, vem comentado nos exemplos do instalador.
- **Impacto:** O mesmo `VIRTAX_API` que funciona no `vx` falha no provider em clusters sem ingress público, exigindo túnel.
- **Reprodução:** `go test -run TestEndpoints ./internal/client  (o teste exige a rejeição de 10.0.0.2)`
- **Correção:** Aceitar esses endereços mediante opção explícita (por exemplo `allow_plaintext = true`), com aviso de que a chave trafega sem TLS. Até lá, destacar a restrição no início do README.

### F-11 · MEDIUM · O servidor simulado é mais permissivo que o Virtax real e esconde os defeitos acima

- **Local:** [internal/acceptance/fake_test.go](../internal/acceptance/fake_test.go), internal/resources (cobertura)
- **Evidência (confirmado por comparação):** Tudo nasce pronto e em execução, `Most` não é arredondado, NotFound vem sem detalhe tipado e não há falha assíncrona. Nos testes unitários, `Create`, `Update`, `Delete`, `ImportState` e `ModifyPlan` têm 0% de cobertura; são exercitados apenas pelo teste de CLI, que é pulado por padrão e não roda em CI. O import cobre 4 recursos, mas não o fork, a imagem nem a cópia.
- **Impacto:** A suíte fica verde com F-01 a F-06 presentes.
- **Reprodução:** Comparar internal/acceptance/fake_test.go com audit/double/double.go.
- **Correção:** Incorporar as regras de `audit/double` ao simulador e promover os testes `TestF*` a regressão após as correções.

### F-12 · MEDIUM · Não há caminho de instalação para um usuário

- **Local:** [README.md](../README.md), raiz do repositório
- **Evidência (confirmado por inspeção):** Faltam manifesto do registry, SHA256SUMS assinado, pacotes com o nome exigido, CI e documentação no formato do registry. O binário Linux nunca foi executado. Também não há data sources para referenciar redes ou discos existentes.
- **Impacto:** Avaliadores precisam compilar em Go. Reduz a competitividade em um hackathon.
- **Reprodução:** `git ls-files`
- **Correção:** Adicionar GoReleaser com assinatura, `terraform-registry-manifest.json`, CI com a matriz tofu/terraform e data sources por ID ou labels.

### V-04 · MEDIUM · Import real cobre só a rede

- **Local:** [scripts/verify.py:131-134](../scripts/verify.py#L131-L134)
- **Evidência (análise do código):** Só `virtax_network.private` é removida e importada. Disco, máquina e Point ficam de fora.
- **Impacto:** Três dos quatro recursos seguem sem prova, e F-03 está em dois deles.
- **Reprodução:** Leitura do fluxo.
- **Correção:** Repetir para `virtax_disk.scratch`, `virtax_machine.source` e `virtax_point.warm`, com HCL ajustado, exigindo plano vazio e os mesmos IDs.

### V-05 · MEDIUM · Drift, reparo e crescimento são conferidos pelo próprio provider, não pelo servidor

- **Local:** [scripts/verify.py:126-138](../scripts/verify.py#L126-L138)
- **Evidência (análise do código):** Após reparar e após crescer o disco, o script só consulta `plan`. Não lê nome nem tamanho via `vx`. Não há comparação do servidor antes e depois de um `plan`.
- **Impacto:** Se o provider ler errado, ele valida a si mesmo. Ausência de mutação no planejamento fica sem prova real.
- **Reprodução:** Leitura do fluxo.
- **Correção:** Ler `vx --json network get` e `vx --json disk get` após cada passo. Tirar o inventário antes e depois de cada `plan` e exigir igualdade.

### V-06 · MEDIUM · A sentinela é opcional, de um tipo só, e apenas sua existência é checada

- **Local:** [scripts/verify.py:17](../scripts/verify.py#L17), [scripts/verify.py:111-112](../scripts/verify.py#L111-L112), [scripts/verify.py:143-144](../scripts/verify.py#L143-L144)
- **Evidência (reproduzido):** No cenário `damaged-sentinel`, o disco externo foi renomeado e mudou de 5 para 9 GiB durante a execução. O resultado foi PASS.
- **Impacto:** Dano a recursos alheios não seria percebido, e a execução sem sentinela também termina como completa.
- **Reprodução:** python audit/livesim/run.py damaged-sentinel
- **Correção:** Exigir sentinelas em modo live e comparar o JSON completo antes e depois. O inventário de V-01 cobre isso para todos os tipos.

### V-07 · LOW · Falhas não ficam registradas na evidência

- **Local:** [scripts/verify.py:47-58](../scripts/verify.py#L47-L58)
- **Evidência (análise do código):** Não há registro final de falha em `checks.jsonl`. `TimeoutExpired` interrompe sem registrar o comando, e o motivo do CLI é descartado.
- **Impacto:** Uma execução paga que falha pode não deixar causa nem lista do que sobrou.
- **Reprodução:** Leitura do fluxo.
- **Correção:** Envolver `main` em try/except/finally que registre passo, erro e inventário restante. Salvar stderr em arquivo privado.

### F-08 · LOW · Limites do servidor não são validados no plano

- **Local:** [internal/resources/schema.go:164-216](../internal/resources/schema.go#L164-L216)
- **Evidência (reproduzido):** Nome com 129 caracteres passa em `plan` e só falha no apply. Limites oficiais: nome 128, chave 63, valor 255, 64 labels (3 já usados pelo provider).
- **Impacto:** Apply parcial evitável.
- **Reprodução:** `AUDIT_CLI=tofu go test -tags audit -count=1 -v -run TestF08 ./audit/repro`
- **Correção:** Validar esses limites em `ValidateConfig`, inclusive para `stack_id` e `resource_key`.

### F-13 · LOW · Dependências com avisos de segurança já corrigidos

- **Local:** [go.mod](../go.mod)
- **Evidência (confirmado (OSV)):** O OSV lista avisos para grpc 1.81.1, x/net 0.51.0, x/text 0.34.0 e x/sys 0.42.0. No binário Linux há símbolos ligados de, entre outros, GO-2026-6348 (exaustão de memória em HTTP/2, grpc), GO-2026-5970 (x/text) e avisos HTTP/2 de x/net. Símbolo ligado não prova que o caminho é alcançável. Nenhum aviso para o Go 1.27.5.
- **Impacto:** Exploração exigiria um endpoint malicioso ou acesso local. O efeito prático maior é reprovação em scanners.
- **Reprodução:** Dados em audit/evidence/osv-linked.json
- **Correção:** Atualizar para grpc 1.83.2 ou superior, x/net 0.64.0, x/text 0.41.0 e x/sys 0.44.0; regenerar THIRD_PARTY.txt e rodar govulncheck na CI.

### F-14 · LOW · NotFound sem detalhe tipado remove o recurso do estado

- **Local:** [internal/resources/lifecycle.go:53-60](../internal/resources/lifecycle.go#L53-L60)
- **Evidência (confirmado por teste existente):** O servidor sempre envia `NoSuch*` com o ID. O provider aceita também um NotFound vazio, e `TestReadAndOwnership` fixa esse comportamento.
- **Impacto:** Um intermediário que devolva NotFound genérico tiraria o objeto do estado. Não foi observado nenhum que faça isso.
- **Reprodução:** `go test -run TestReadAndOwnership ./internal/resources`
- **Correção:** Exigir o detalhe tipado correspondente e tratar o NotFound genérico como erro.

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
