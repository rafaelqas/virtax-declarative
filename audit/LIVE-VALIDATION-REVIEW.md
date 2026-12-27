# Revisão do procedimento de validação real

Alvo: [scripts/verify.py](../scripts/verify.py) no commit `e610fb6`. **Nada foi executado contra um cluster real.**

## Conclusão

**Não executar ainda.** O roteiro é cuidadoso e comprova bem a continuidade da memória, mas pode terminar com `live validation complete` deixando recursos cobrados no servidor, sem isolamento entre origem e fork, ou com um recurso alheio danificado. Isso foi demonstrado, não suposto.

## Como foi testado

O ramo real do script foi executado contra um simulador local com defeitos injetados. Só duas linhas foram trocadas em memória: a exigência de `https` e a pasta de saída. Um bom roteiro deveria reprovar todos os cenários com defeito.

| Cenário | Defeito injetado | Resultado do script | Avaliação |
|---|---|---|---|
| `healthy` | nenhum | PASS | Correto |
| `restarted-fork` | fork reinicia em vez de retomar | FAIL | **Correto, detectou** |
| `leaked-disks` | servidor confirma a remoção, mas mantém os discos | PASS | **Falso positivo:** 3 discos sobraram |
| `shared-memory` | origem e fork compartilham a memória | PASS | **Falso positivo** |
| `dead-source` | origem para quando o fork nasce | PASS | **Falso positivo** |
| `damaged-sentinel` | disco externo renomeado e aumentado de 5 para 9 GiB | PASS | **Falso positivo** |
| `transient-error` | uma única consulta falha | FAIL | Para, mas deixa um disco fora do estado (F-01) |

## O que cada etapa realmente demonstra

| Requisito | Situação | Por quê |
|---|---|---|
| Continuidade após captura e fork | **Demonstra** | O `run_id` do Redis é gerado a cada início do processo. ID igual em máquinas diferentes, mais o marcador, é prova forte (linhas 116-123). |
| Isolamento entre origem e fork | **Não demonstra** | Não há escrita divergente depois do fork (V-02). |
| Nenhuma mutação durante o plano | **Não demonstra** | O servidor não é comparado antes e depois. Só há prova local, no teste de CLI (V-05). |
| Segundo plano sem mudanças | **Demonstra** | `plan(0)` nas linhas 126, 134 e 138. |
| Detecção e reparo de drift | **Parcial** | Detecta uma renomeação externa real. O reparo é conferido só pelo provider (V-05). |
| Import dos recursos | **Parcial** | Só a rede, 1 de 4 tipos (V-04). |
| Crescimento de disco | **Parcial** | O tamanho final não é lido no servidor (V-05). |
| Rejeição de encolhimento | **Demonstra no plano** | O provider rejeita antes de chamar o servidor. O script não confirma que o tamanho ficou igual. |
| Preservação do estado em falhas | **Não demonstra** | O estado nunca é comparado após uma falha (V-03). |
| Remoção efetiva dos recursos | **Não demonstra** | Só verifica `tofu state list` (V-01). |
| Preservação de sentinelas externas | **Não demonstra** | Opcional, só disco, e só confere se existe (V-06). |

### Estado vazio não é servidor vazio

`tofu state list` lê um arquivo local. Ele fica vazio em pelo menos três situações com recursos ainda ativos: o servidor confirma e não remove, uma criação falha e nunca entra no estado (F-01), ou alguém executa `state rm`.

Filtrar o servidor por `stack_id` também não basta. Os discos congelados de um Point são criados pelo Virtax **sem labels**, portanto um vazamento deles ficaria invisível. É preciso comparar o inventário completo.

## Correções obrigatórias antes de gastar créditos

As checagens de inventário e isolamento de memória já estão escritas em [proposed.py](livesim/proposed.py), prontas para portar ao `verify.py`. Elas foram **testadas no simulador**, não em um Virtax real:

| Cenário | Script atual | Com as checagens propostas |
|---|---|---|
| `healthy` | PASS | PASS |
| `leaked-disks` | PASS (errado) | FAIL: inventário diferente após a limpeza |
| `shared-memory` | PASS (errado) | FAIL: fork não isolado |
| `dead-source` | PASS (errado) | FAIL: origem não aceita escrita após o fork |
| `damaged-sentinel` | PASS (errado) | FAIL: inventário diferente após a limpeza |

Para repetir: `python audit/livesim/run.py leaked-disks --proposed`. A espera da limpeza é encurtada no simulador (2 tentativas em vez de 30).

O código proposto cobre V-01, a parte de memória de V-02, um plano de V-05 e a sentinela de disco de V-06. **V-03, V-04 e V-07 ainda precisam ser escritos.**

1. **Inventário (V-01, V-06).** Usar cluster dedicado, pois outro usuário criando recursos invalida a comparação. O código compara ID, nome, tamanho e labels, e ignora campos que mudam sozinhos. A listagem padrão do `vx` inclui os discos congelados. Criar uma sentinela de cada tipo, não só disco, e tornar isso obrigatório.
2. **Isolamento (V-02).** Além da memória, gravar um arquivo diferente em cada disco e conferir que endereços e IDs de disco são distintos.
3. **Estado após falha (V-03).** Comparar `tofu state pull` antes e depois de: encolhimento rejeitado, chave inválida e endpoint inalcançável. Criar também um disco com imagem inexistente e exigir que ele apareça no estado e seja removido pelo destroy.
4. **Import (V-04).** Repetir para disco, máquina de origem e Point. O fork exige F-03 corrigido.
5. **Leitura independente (V-05).** Repetir a comparação de inventário em volta de todos os `plan`. Conferir no `vx` o nome reparado e o tamanho de 2 GiB. Após o encolhimento rejeitado, confirmar que segue em 2 GiB.
6. **Falhas (V-07).** Envolver `main` em `try/except/finally` que registre a etapa, o erro e o inventário restante. Tratar `TimeoutExpired`. Não destruir automaticamente: a retenção atual para inspeção é uma boa escolha.

## Reforços opcionais

- Fixar a imagem Redis por digest.
- Registrar `uptime_in_seconds` da origem e do fork como segunda prova de continuidade.
- Executar o fluxo também com Terraform, já que o script só usa `tofu`.

## Critério para liberar a execução real

- [ ] F-01, F-02 e F-03 corrigidos, com os `TestF*` correspondentes passando.
- [ ] Com o `verify.py` corrigido, `leaked-disks`, `shared-memory`, `dead-source` e `damaged-sentinel` resultam em FAIL.
- [ ] `healthy` continua em PASS e `transient-error` passa ou não deixa órfãos.
- [ ] Cluster dedicado, orçamento máximo e responsável pela limpeza manual definidos.
- [ ] Execução autorizada explicitamente pelo dono do projeto.
