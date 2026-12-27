# Relatório de remediação: Virtax Declarative 0.1.1

27 de dezembro de 2026 · base auditada `e610fb6` · integrado à `main` local, candidata `v0.1.1-rc.1` · código testado no commit `c3f1f4c`

## Parecer: READY WITH CONDITIONS

Os 21 achados foram tratados: 17 corrigidos, 3 resolvidos com comportamento seguro e documentado (F-05, F-09, F-10) e 1 corrigido localmente com a publicação pendente (F-12). Nenhum BLOCKER ou HIGH ficou aberto.

**Nada foi executado em infraestrutura Virtax real.** Toda a evidência vem de um servidor simulado, escrito a partir do código oficial da v0.1.21. O parecer diz que o projeto pode ir para a validação real, não que ela passou.

Condições para executar o roteiro real:

1. Cluster **dedicado**, na versão v0.1.21, com limite de gasto, horário de término e responsável por desligar o host.
2. API com TLS e nome DNS, ou túnel SSH até o nó de controle.
3. As quatro sentinelas externas criadas à mão, uma de cada tipo.
4. Chave de API só para essa execução, com validade.
5. Um computador Linux ou macOS com `vx` v0.1.21, pois não há `vx` para Windows.

O [checklist operacional](../docs/operator-checklist.md) cobre cada item, e o [procedimento](../docs/demo.md) cobre a execução e a recuperação.

## Critérios obrigatórios

| # | Critério | Resultado | Prova |
|---|---|---|---|
| 1 | Nenhum BLOCKER ou HIGH sem resolução comprovada | Atendido no simulador | Testes de F-01, F-02, F-03 e cenários de V-01, V-02, V-03 |
| 2 | O cenário saudável continua passando | Atendido | `healthy` nas duas CLIs, em Windows e Linux |
| 3 | Os quatro cenários antes aprovados por engano são detectados | Atendido | `leaked-disks`, `shared-memory`, `dead-source`, `damaged-sentinel` |
| 4 | Falhas transitórias não deixam órfãos silenciosos | Atendido, com o limite 2 abaixo | `TestF01_*`, `TestF06_*`, `transient-errors` |
| 5 | Configuração inválida não causa substituição inesperada | Atendido | `TestF02_*`, `TestF08_LimitsAtPlan` |
| 6 | Import não causa destruição inesperada | Atendido | `TestF03_*`, etapa import de `healthy` |
| 7 | Recursos externos ficam intactos | Atendido | `TestP02_ForeignObjectsSurvive`, sentinelas comparadas campo a campo |
| 8 | Nenhuma credencial no estado ou na evidência | Atendido | `TestP03_KeyStaysOutOfLogsAndState`, busca pela chave em todos os arquivos de cada ensaio |

## O que foi executado

| Verificação | Windows | Linux (WSL 2) |
|---|---|---|
| Suíte de CLI, OpenTofu 1.13.13 | 27 de 27 | 27 de 27 |
| Suíte de CLI, Terraform 1.14.6 | 27 de 27 | 27 de 27 |
| Testes unitários | passam | passam |
| Ensaio do roteiro real, 15 cenários, OpenTofu | 15 de 15 (*) | 15 de 15 |
| Ensaio do roteiro real, 15 cenários, Terraform | 15 de 15 | 15 de 15 |
| Recuperação manual de `docs/demo.md`, 6 pontos de falha, nas duas CLIs | não repetida | 12 de 12, `--compare` com exit 0 |
| `govulncheck` | nenhum aviso | nenhum aviso |

- (*) Dois cenários, `growth-not-kept` e `leaked-disks`, caíram na primeira tentativa porque o Windows ficou sem memória com três cargas em paralelo. O roteiro acusou a falha. Repetidos sem carga, passaram. Os dois registros estão em `evidence/windows/simulate/first-attempt/`.
- Os ensaios e a suíte no Linux usaram os binários finais de `dist/`. A suíte no Windows usou o mesmo código, compilado com medição de cobertura: 86,2% em `resources`, 66,7% em `client`.
- `go mod verify`, `go vet` e a regeneração dos bindings passam sem diferenças. `THIRD_PARTY.txt` foi regenerado e cobre os 24 módulos ligados, iguais em Windows, Linux e macOS.
- Os arquivos de distribuição saíram idênticos na pasta de trabalho e em um clone limpo. Os de macOS e Linux arm64 foram só compilados, nunca executados.

### Testes originais e reproduções da auditoria, sem alterações

| Conjunto | Resultado | Divergências, todas intencionais |
|---|---|---|
| Testes unitários de `e610fb6` | 6 de 7 | `TestReadAndOwnership` exige esquecer o objeto após NotFound sem detalhe, que é o próprio F-14 |
| `TestCLI` de `e610fb6`, nas duas CLIs | para perto do fim | Importa o Point e depois espera que `revision` o substitua, que é o próprio F-03. A versão atual mantém as demais asserções e segue pela destruição explícita |
| Reproduções da auditoria, nas duas CLIs | 11 de 15 (antes, 3 de 15) | F-02 exige aplicar o valor incompatível. F-03 exige que o plano com `point_id` passe. F-05 exige a mesma chave em dois objetos. F-09 exige exit 2 |

Nessas quatro, a parada agora ocorre antes de qualquer mutação indevida, com a explicação na mensagem.

## Integração e revisão final

- A branch entrou na `main` local com um commit de merge, sem reescrever o histórico. O código, os scripts e os exemplos são idênticos aos do commit testado, `c3f1f4c`. Só mudaram documentos, `.gitignore`, relatórios e evidências.
- **A primeira versão das instruções de recuperação tinha dois erros.** O `destroy` com a configuração no lugar é recusado em 3 dos 6 pontos de falha testados, e `vx machine stop` precisa de `--wait` antes de `remove`. As instruções agora retiram os blocos `resource` antes do `destroy`. O registro está em [evidence/recovery](evidence/recovery/recovery.log).
- Depois de importar, o `destroy` pode falhar uma vez com "disco em uso", porque o estado de um objeto importado não guarda dependências. Repetir resolve.
- Os binários 0.1.0 saíram de `bin/` para `archive/`, com outro nome e sem extensão executável. Só `dist/` tem binários para uso.
- A remoção das sentinelas segue as regras do código oficial v0.1.21 e não foi executada, pois o simulador não cobre esses comandos.

## Achados

| ID | Severidade | Problema | Situação | Commits |
|---|---|---|---|---|
| F-01 | BLOCKER | Create descarta do estado um objeto que já existe no servidor | corrigido | 9b91575 |
| V-01 | BLOCKER | A limpeza é declarada comprovada só porque o estado local ficou vazio | corrigido | 6f72569 |
| F-02 | HIGH | `max_memory_bytes` fora do passo de 128 MiB quebra o apply e planeja substituir a máquina | corrigido | e4f3107 |
| F-03 | HIGH | Importar um fork ou Point planeja destruí-lo | corrigido | e4f3107 |
| V-02 | HIGH | O isolamento entre origem e fork nunca é testado | corrigido | 6f72569 |
| V-03 | HIGH | Preservação do estado diante de falhas não é exercitada | corrigido | 6f72569, c3f1f4c |
| F-04 | MEDIUM | Destroy nunca termina para máquina em worker morto | corrigido | 9b91575 |
| F-05 | MEDIUM | `create_before_destroy` é impossível | comportamento seguro e documentado | 9b91575, c84d54a |
| F-06 | MEDIUM | Reconciliação faz um único List e `NoLeader` vira resultado desconhecido | corrigido | a7ce8f2, 9b91575 |
| F-07 | MEDIUM | Diagnósticos seguros, mas sem informação para agir | corrigido | 9b91575 |
| F-09 | MEDIUM | Máquina parada fora do provider não aparece como drift | comportamento seguro e documentado | 9b91575, c84d54a |
| F-10 | MEDIUM | API por IP privado ou nome interno não é aceita | comportamento seguro e documentado | 9b91575, c84d54a |
| F-11 | MEDIUM | O servidor simulado é mais permissivo que o Virtax real e esconde os defeitos acima | corrigido | 4f641e8 |
| F-12 | MEDIUM | Não há caminho de instalação para um usuário | corrigido localmente, publicação pendente | e97ce83, c84d54a |
| V-04 | MEDIUM | Import real cobre só a rede | corrigido | 6f72569 |
| V-05 | MEDIUM | Drift, reparo e crescimento são conferidos pelo próprio provider, não pelo servidor | corrigido | 6f72569 |
| V-06 | MEDIUM | A sentinela é opcional, de um tipo só, e apenas sua existência é checada | corrigido | 6f72569 |
| V-07 | LOW | Falhas não ficam registradas na evidência | corrigido | 6f72569, c84d54a |
| F-08 | LOW | Limites do servidor não são validados no plano | corrigido | e4f3107 |
| F-13 | LOW | Dependências com avisos de segurança já corrigidos | corrigido | eb06904 |
| F-14 | LOW | NotFound sem detalhe tipado remove o recurso do estado | corrigido | 9b91575 |

### F-01 · BLOCKER · Create descarta do estado um objeto que já existe no servidor

**Corrigido.** O ID e o estado parcial são gravados assim que o Virtax confirma a criação, em qualquer saída do Create. Valores ainda desconhecidos viram null e o CLI marca o recurso como tainted. O polling tolera indisponibilidade até o prazo. Se a resposta da criação se perde, a busca continua por até 30 s, inclusive após Ctrl-C. A criação nunca é reenviada às cegas.

Testes: TestF01_FailedImage; TestF01_TransientErrors; TestF01_Timeout; TestF01_Interrupt; scripts/simulate.py · transient-errors; scripts/simulate.py · healthy (etapas failed create e interrupted create).

Restante: Matar o processo do CLI (kill -9, queda de energia) antes de ele gravar o estado ainda pode deixar um objeto fora do estado. Ele fica identificável pelos labels, e a próxima criação é recusada citando o ID.

### V-01 · BLOCKER · A limpeza é declarada comprovada só porque o estado local ficou vazio

**Corrigido.** O inventário completo do servidor, lido com o vx oficial e incluindo discos congelados sem labels, é registrado antes e precisa ser idêntico depois. Estado vazio não conta mais como prova. Sobras são listadas e nunca removidas automaticamente.

Testes: scripts/simulate.py · leaked-disks; scripts/simulate.py · stranger; scripts/simulate.py · damaged-sentinel.

Restante: Exige cluster dedicado: qualquer atividade de terceiros faz a checagem falhar.

### F-02 · HIGH · `max_memory_bytes` fora do passo de 128 MiB quebra o apply e planeja substituir a máquina

**Corrigido.** O plano recusa max_memory_bytes e memory_bytes fora do passo de 128 MiB, contado como o servidor conta, e sugere os dois valores válidos mais próximos. Valores só conhecidos no apply são conferidos antes do envio.

Testes: TestF02_MaximumOffStep; TestF02_UnknownMaximum; TestF02_Resize.

Restante: A reprodução original da auditoria exige aplicar o valor incompatível e por isso continua parando, agora no plano e sem nenhuma mutação.

### F-03 · HIGH · Importar um fork ou Point planeja destruí-lo

**Corrigido.** Objetos importados recebem uma marca no estado privado. Se a configuração os substituiria, o plano falha, lista cada argumento divergente e não planeja nada. A origem (image, copy_from, point_id, revision) não é adotada, pois o Virtax não a informa.

Testes: TestF03_ImportedOrigin; TestF03_ImportedMismatch; TestF03_ImportBlock; scripts/simulate.py · healthy (etapa import).

Restante: Para substituir de propósito é preciso igualar a configuração, destruir com -target e aplicar de novo. O teste TestCLI original esperava a substituição de um Point importado e diverge nesse ponto.

### V-02 · HIGH · O isolamento entre origem e fork nunca é testado

**Corrigido.** Depois do fork, cada lado grava valores diferentes em memória e em disco e lê de volta nos dois sentidos. O cache de páginas é esvaziado antes da leitura do disco. IDs de máquina, disco e endereço precisam ser distintos, e a origem precisa seguir com o mesmo processo.

Testes: scripts/simulate.py · shared-memory; scripts/simulate.py · shared-disk; scripts/simulate.py · restarted-fork; scripts/simulate.py · dead-source; scripts/simulate.py · restarted-source; scripts/simulate.py · read-only-proc.

Restante: Se o guest não permitir esvaziar o cache, o resultado é INCOMPLETE, não PASSED.

### V-03 · HIGH · Preservação do estado diante de falhas não é exercitada

**Corrigido.** O significado do estado (recursos, valores e status, sem serial, lineage nem fase) e o inventário são comparados em volta de chave inválida, API inalcançável e encolhimento recusado. Uma criação com imagem inexistente e outra interrompida precisam aparecer no estado e ser removidas.

Testes: scripts/simulate.py · healthy (etapas state survives failures, failed create e interrupted create); TestStateSurvivesRefusedAccess.

Restante: Se a criação terminar antes da interrupção, a afirmação fica como não comprovada.

### F-04 · MEDIUM · Destroy nunca termina para máquina em worker morto

**Corrigido.** Destroy pede Stop, espera no máximo 30 s e então repete Remove até o prazo, conferindo a propriedade a cada vez. O próprio Virtax recusa Remove se a máquina ainda pode estar rodando e o aceita se o worker morreu.

Testes: TestF04_Destroy; TestF04_StuckMachineStaysTracked.

### F-05 · MEDIUM · `create_before_destroy` é impossível

**Comportamento seguro e documentado.** A recusa foi mantida, acontece antes de qualquer mutação e agora explica a saída: uma resource_key própria por geração. Aceitar chaves duplicadas impediria distinguir uma resposta perdida de uma duplicata.

Testes: TestF05_CreateBeforeDestroy.

Restante: create_before_destroy com a mesma resource_key continua indisponível. A reprodução original segue parando nesse ponto.

### F-06 · MEDIUM · Reconciliação faz um único List e `NoLeader` vira resultado desconhecido

**Corrigido.** A reconciliação repete List por até 30 s. NoLeader e DiskNotLetGo, que afirmam por tipo que nada foi feito, permitem repetir a escrita por até 10 s. OutcomeUnknown nunca é repetido.

Testes: TestF06_LostReply; TestF06_UnknownOutcome; TestF06_Leader; TestF06_BusyDisk.

Restante: Não há garantia de execução exatamente uma vez, porque o protocolo não oferece chave de idempotência.

### F-07 · MEDIUM · Diagnósticos seguros, mas sem informação para agir

**Corrigido.** As recusas tipadas do Virtax viram orientação específica com enums, tamanhos e IDs validados. Texto livre do servidor continua fora dos diagnósticos.

Testes: TestF07_Diagnostics.

### F-09 · MEDIUM · Máquina parada fora do provider não aparece como drift

**Comportamento seguro e documentado.** O refresh avisa, com ID e fase, quando uma máquina não está rodando ou um disco ou Point falhou. O provider não gerencia energia, então não planeja mudança.

Testes: TestF09_StoppedMachine.

Restante: plan -detailed-exitcode continua em 0 com a máquina parada. Automação precisa observar o aviso. A reprodução original exige exit 2 e segue parando.

### F-10 · MEDIUM · API por IP privado ou nome interno não é aceita

**Comportamento seguro e documentado.** A proteção TLS não mudou. A mensagem explica as duas saídas: [cluster.api] com nome e certificado, ou túnel SSH. O roteiro real aceita o túnel com --tunnel.

Testes: TestF10_PlaintextRemote.

Restante: IP privado e nome interno sem TLS continuam recusados de propósito.

### F-11 · MEDIUM · O servidor simulado é mais permissivo que o Virtax real e esconde os defeitos acima

**Corrigido.** O simulador permissivo foi trocado por um que segue as recusas, os passos de memória e a conclusão assíncrona do código oficial, com mais de 20 falhas configuráveis. 27 testes de CLI o usam nas duas CLIs.

Testes: internal/double/double.go; internal/acceptance (27 testes).

Restante: Continua sendo a nossa leitura do código oficial, não o Virtax real.

### F-12 · MEDIUM · Não há caminho de instalação para um usuário

**Corrigido localmente, publicação pendente.** scripts/release.py gera arquivos reproduzíveis para cinco plataformas no formato dos registries, com SHA256SUMS e manifesto. O README explica a instalação por mirror. Há CI para Linux e Windows com as duas CLIs, e a imagem da demonstração está fixada por digest.

Testes: scripts/release.py executado duas vezes com hashes iguais; init a partir do mirror em todos os testes.

Restante: Assinatura GPG, namespace e publicação dependem do dono do projeto. O CI nunca foi executado, porque nada foi publicado.

### V-04 · MEDIUM · Import real cobre só a rede

**Corrigido.** Os sete objetos dos quatro tipos são importados, com origem e fork, e o plano seguinte precisa ser vazio. Antes disso, o fork e um disco são importados com a configuração original para provar a recusa.

Testes: scripts/simulate.py · healthy (etapa import).

### V-05 · MEDIUM · Drift, reparo e crescimento são conferidos pelo próprio provider, não pelo servidor

**Corrigido.** Nome reparado e tamanho de 2 GiB são lidos no servidor pelo vx. O inventário é comparado em volta de todos os planos.

Testes: scripts/simulate.py · planning-writes; scripts/simulate.py · growth-not-kept.

### V-06 · MEDIUM · A sentinela é opcional, de um tipo só, e apenas sua existência é checada

**Corrigido.** É obrigatório haver uma sentinela de cada tipo, criada fora do roteiro. Nome, labels, tags, tamanho e demais campos estáveis precisam ficar iguais.

Testes: scripts/simulate.py · damaged-sentinel; scripts/simulate.py · missing-sentinel.

Restante: Dispensar um tipo exige --without-sentinel e leva a INCOMPLETE.

### V-07 · LOW · Falhas não ficam registradas na evidência

**Corrigido.** Toda saída, inclusive timeout e Ctrl-C, grava summary.json com etapa, erro, afirmações comprovadas e sobras. A saída bruta fica em private/ e só report/ é compartilhável. A recuperação manual está em docs/demo.md, com um modo --compare somente leitura. A recuperação foi corrigida após a integração e testada em seis pontos de falha, nas duas CLIs.

Testes: scripts/simulate.py · hung-client; scripts/simulate.py · e todos os cenários com falha.

Restante: report/ contém IDs de objetos e deve ser lido antes de compartilhar.

### F-08 · LOW · Limites do servidor não são validados no plano

**Corrigido.** Limites de nome, labels e quantidade são conferidos no plano, em caracteres, como no servidor.

Testes: TestF08_LimitsAtPlan.

Restante: Os limites são os da v0.1.21.

### F-13 · LOW · Dependências com avisos de segurança já corrigidos

**Corrigido.** grpc 1.83.2, x/net 0.64.0, x/text 0.44.0 e x/sys 0.50.0. O govulncheck apontava 11 avisos alcançáveis e agora não aponta nenhum, para Windows e Linux.

Testes: remediation/evidence/dependencies.

Restante: Vale para a base de avisos de 27/12/2026. Avisos restantes no OSV são de módulos que não entram no binário.

### F-14 · LOW · NotFound sem detalhe tipado remove o recurso do estado

**Corrigido.** O estado só esquece um objeto quando o Virtax o nomeia como inexistente, por tipo, em duas leituras seguidas. NotFound sem detalhe mantém o estado.

Testes: TestF14_Absence.

Restante: Um teste unitário original exigia o comportamento antigo. A asserção foi trocada de propósito.

As observações não reproduzidas da auditoria também foram tratadas: o bloqueio de criação agora é por chave, e uma ausência só vale após duas leituras. O keepalive ficou de fora, como no cliente oficial.

## Limitações restantes

1. **Sem validação real.** Continuidade do guest, tempos, permissões, TLS remoto e a resposta do `vx` verdadeiro nunca foram observados. O roteiro pode precisar de ajuste no primeiro contato.
2. **Sem execução exatamente uma vez.** Se o CLI for morto antes de gravar o estado, ou se o resultado seguir desconhecido após 30 s, o objeto só é achado pelos labels. O provider recusa criar outro com a mesma chave e informa o ID.
3. **Origem de importados é desconhecida.** O Virtax não a informa e o provider não a supõe.
4. **Energia não é gerenciada.** Máquina parada gera aviso, não mudança no plano.
5. **`create_before_destroy`** exige uma `resource_key` por geração.
6. **API por IP privado sem TLS** é recusada. A saída é o túnel. Por ele, o `vx` ainda pode seguir o endereço próprio do líder em texto claro, se conseguir alcançá-lo.
7. **Sem data sources.** Ficaram de fora para não ampliar o escopo.
8. **Sem publicação nem assinatura.** Dependem da chave GPG e do namespace do dono. O CI nunca rodou no GitHub.
9. **Conexão morta** só é percebida pelo prazo da operação.
10. **Dependências:** o resultado vale para a base de avisos de 27/12/2026.

## Binários

Hashes em [CHECKSUMS.txt](CHECKSUMS.txt). Os arquivos estão em `dist/`, fora do Git. `python scripts/release.py`, com Go 1.27.5, gera os mesmos bytes a partir deste código.

## Como repetir

```sh
go test -count=1 ./...
VIRTAX_TEST_CLI=tofu go test -count=1 -v ./internal/acceptance
VIRTAX_TEST_CLI=terraform VIRTAX_TEST_ADDR=::1 go test -count=1 -v ./internal/acceptance
python scripts/simulate.py --all --cli tofu
python scripts/release.py
sh scripts/linux_prepare.sh DOWNLOADS OUTPUT.tar   # depois, como root no Linux: scripts/linux.sh OUTPUT.tar LOGS
```

## Arquivos

| Arquivo | Conteúdo |
|---|---|
| [FINDINGS-RESOLUTION.json](FINDINGS-RESOLUTION.json) | Os 21 achados, com solução, commits, testes e o que resta |
| [BEFORE-AFTER.md](BEFORE-AFTER.md) | Comportamento antes e depois |
| [evidence/](evidence/) | Registros de testes, ensaios e dependências, sem caminhos locais nem credenciais |
| [audit/](../audit/AUDIT-REPORT.md) | Auditoria original, congelada na tag `audit-baseline-e610fb6` |
