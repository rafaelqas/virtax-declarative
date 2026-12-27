# Antes e depois

"Antes" é o commit `e610fb6`, com os registros em [audit/evidence](../audit/evidence/). "Depois" é a versão 0.1.1, com os registros em [evidence](evidence/). Os dois lados usam servidores simulados. Nenhum resultado vem de um cluster real.

## Provider

| Situação | Antes | Depois |
|---|---|---|
| Imagem inexistente | O disco fica no servidor e some do estado | Fica no estado como tainted, e o destroy o remove |
| Uma falha de rede durante a espera | Apply falha e deixa um órfão | A espera continua e o apply conclui |
| Prazo esgotado ou Ctrl-C na criação | Órfão | Objeto no estado |
| `max_memory_bytes` fora do passo | A máquina é criada, o apply falha e o plano seguinte quer substituí-la | Recusado no plano, com os dois valores válidos mais próximos |
| Fork importado com `point_id` | O plano o destrói e recria | O plano falha, explica e não muda nada |
| Destroy com o worker morto | Nunca termina | Conclui |
| Cluster sem líder por um momento | "Resultado desconhecido" | Repete, porque o servidor afirma que nada foi feito |
| Resposta da criação perdida | Uma única busca | Busca por até 30 s, sem reenviar |
| Recusa do servidor | Só o código gRPC | O motivo e o que fazer |
| Nome longo demais | Falha no meio do apply | Recusado no plano |
| Máquina parada por fora | Silêncio | Aviso com ID e fase. O plano segue vazio |
| NotFound sem detalhe, como o de um proxy | O objeto sai do estado | O estado é mantido |
| `create_before_destroy` com a mesma chave | Recusado sem explicação | Recusado antes de mudar algo, com a alternativa |

## Roteiro de validação real

| Cenário | Antes | Depois |
|---|---|---|
| Tudo saudável | PASS | PASSED |
| Discos vazados | **PASS** | FAILED: o servidor difere do início, com os quatro IDs |
| Memória compartilhada | **PASS** | FAILED: origem e fork compartilham memória |
| Origem morta após o fork | **PASS** | FAILED: a origem parou de responder |
| Sentinela alterada | **PASS** | FAILED: o servidor difere do início, com o ID |
| Fork reiniciado | FAIL | FAILED |
| Erro transitório | FAIL, com sobras | PASSED, sem sobras |
| Disco compartilhado | não testado | FAILED |
| Origem reiniciada | não testado | FAILED |
| Plano que altera o servidor | não testado | FAILED |
| Crescimento que o servidor não guarda | não testado | FAILED |
| Objeto de terceiro que aparece no meio | não testado | FAILED, e o objeto não é removido |
| `vx` travado | não testado | FAILED, com o resumo gravado |
| Cache do guest não pode ser esvaziado | não testado | INCOMPLETE |
| Falta uma sentinela | opcional | INCOMPLETE, e só com opção explícita |

## Números

| | Antes | Depois |
|---|---|---|
| Reproduções da auditoria que passam | 3 de 15 | 11 de 15, e as outras 4 divergem de propósito |
| Testes de CLI por ferramenta | 1 | 27 |
| Avisos alcançáveis nas dependências | 11 | 0 |
| Tipos importados no roteiro real | 1 de 4 | 4 de 4 |
| Sistemas em que os testes rodaram | Windows | Windows e Linux |
