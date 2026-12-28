# Validação em infraestrutura real: Virtax Declarative 0.1.1 RC1

27 e 28 de dezembro de 2026 (UTC) · Virtax 0.1.21 (`defc4b8`) · um servidor Boxd em Frankfurt, 16 vCPU e 32 GiB · provider do commit `1b70bb2`, tag `v0.1.1-rc.1`

## Resultado

**Aprovado no ambiente testado, sem nenhuma alteração no código do provider.** Os binários testados são os de `dist/`, com os hashes de [CHECKSUMS](../remediation/CHECKSUMS.txt): `827d77dd…` (linux/amd64) e `4d296865…` (windows/amd64).

| Prova no cluster real | OpenTofu 1.13.13 | Terraform 1.14.6 | Evidência |
|---|---|---|---|
| Roteiro completo do RC1, no servidor (Linux) | 16 de 16 | 16 de 16 | [relatórios](evidence/live/) |
| Roteiro completo, do Windows por túnel SSH | 16 de 16 | não executado | [relatório](evidence/live/live-20261228t000719z-ce1aeb3b-windows/report/summary.json) |
| Recuperação após falha, em sete pontos | 7 de 7 | 7 de 7 | [07](evidence/07-recovery.txt) |
| Resposta perdida, SIGKILL e serviços reiniciados | 8 de 8 | 8 de 8 | [08](evidence/08-faults.jsonl) |
| Endereços, crescimento a quente e nova revisão | 5 de 5 | 5 de 5 | [09](evidence/09-features.jsonl) |
| Reinício do servidor com a pilha viva | passou | não executado | [10](evidence/10-reboot.txt) |

## Objetivos

| Objetivo | O que foi observado |
|---|---|
| Criação e captura | Sete recursos criados. O Point de uma máquina em execução ficou pronto em cerca de 1 s. |
| Clonagem e continuidade | O fork tem outro ID, outro disco e outro endereço, com o mesmo `run_id` do Redis, o valor em memória e o arquivo em disco. |
| Isolamento | Escritas posteriores em memória e em disco ficam no lado que as fez, com o cache de página esvaziado. A origem continuou o mesmo processo. |
| Idempotência | Segundo plano vazio em todas as execuções. Nenhum objeto duplicado, inclusive com resposta perdida. |
| Importação | Sete objetos importados com plano vazio. Uma configuração que substituiria a máquina ou o disco importado foi recusada. |
| Drift | Renomear a rede com `vx` gerou um único update. O servidor mostrou o reparo. |
| Recuperação | O procedimento de [demo.md](../docs/demo.md#after-a-failure) deixou o servidor igual ao inventário inicial nas 14 vezes. O passo 7, só com `vx`, foi executado pela primeira vez. |
| Destruição segura | Quatro objetos externos e o disco congelado do Point mantiveram o mesmo inventário (SHA-256 `f0ed95c2…`) do começo ao fim. O arquivo de 64 MiB da sentinela conservou o hash, também após o reinício do servidor. |

### Falhas provocadas

- **Resposta perdida, rede de volta:** o objeto foi reencontrado pelos rótulos e entrou no estado.
- **Resposta perdida, API fora:** o provider informou `outcome unknown` e não repetiu a criação. O apply seguinte indicou o ID existente e não criou outro.
- **SIGKILL na CLI e no provider durante a criação:** disco e máquina ficaram fora do estado. Os dois foram importados pelo ID da mensagem, e o plano terminou vazio, com sete objetos.
- **Control plane parado:** plan e apply falharam sem alterar o estado.
- **Worker reiniciado:** mesmos processos e mesmos IDs.
- **Servidor reiniciado:** o Virtax religou as máquinas, com plano vazio e IDs iguais. A memória não sobrevive a esse reinício, como esperado; o disco sobreviveu.

## Host

Ubuntu 24.04.5, kernel `6.18.0-boxd6`. Os headers e o DKMS 3.0.11 vieram do repositório apt da Boxd, pelos pacotes `dkms` e `linux-headers-$(uname -r)`. `make kernelrelease` devolveu o mesmo kernel, e o módulo `virtax_host` 0.1.21 foi compilado e carregado. A verificação criou uma VM e uma vCPU por `/dev/kvm`. A instalação levou 1 min 49 s, sem o erro de portas 7401/7402.

**Disco:** a máquina tem 97,87 GiB. Com o pool de 64 GiB e a reserva de 20 GiB, sobravam 1,23 GiB antes dos headers e 0,86 GiB depois. Removi da máquina descartável navegadores e o runner do GitHub que vêm na imagem, o que elevou a folga para cerca de 2,4 GiB. O arquivo do pool é esparso: os testes escreveram menos de 1 GiB.

## Defeitos encontrados

Nenhum no provider. Três na documentação, corrigidos:

1. O checklist pedia uma chave feita com `vx key create`. O Virtax não deixa uma chave de API criar outra, e um cluster novo não tem login. O caminho é `virtax-control key`, no nó de controle, que não oferece validade.
2. O checklist dizia que o `vx` não tem versão para Windows. A 0.1.21 tem.
3. Dois comportamentos passaram a constar do guia: uma CPU acrescentada aparece no convidado de 0,7 a 0,9 s depois do apply, e quem aumentou o disco por variável precisa informá-la também no destroy.

Os scripts novos desta validação também falharam antes de passar: um `pkill` atingiu o próprio teste, dois passos de importação não seguiam o guia, uma leitura de CPU foi feita cedo demais, e a primeira gravação da demonstração não removia a pilha. Em cada caso o provider havia agido como documentado. Os objetos deixados foram removidos pelo procedimento, e a comparação com o inventário inicial foi zerada antes de repetir. Os relatórios de todas as execuções no servidor, inclusive essas, estão em [all-run-reports.tar.gz](evidence/all-run-reports.tar.gz). Nele, `FAILED` com “stopped for this test” é a interrupção proposital dos testes de recuperação.

Regressão local depois das correções: testes de unidade, aceitação com OpenTofu e com Terraform, `go vet` e verificação offline, todos aprovados.

## Custo e estado final

| | |
|---|---|
| Servidor | `virtax-rc1`, de 23:34:43 a 00:17:56 UTC: 43 min das 4 h autorizadas |
| Exclusão automática | Definida na própria criação, para 03:34:43 UTC |
| Consumo | US$ 0,06 pelo uso por máquina. O lançamento final no extrato ainda estava pendente às 00:25 UTC |
| Recarga automática | Desligada antes e depois. Nenhuma compra, nenhuma fatura |
| Recursos restantes | Nenhuma máquina, disco ou snapshot, em todas as regiões |
| Chaves do cluster | Revogadas antes da exclusão |

O painel e a CLI da Boxd mostram cota de 8 vCPU por máquina, mas a API aceitou 16.

## O que continua sem prova

- **API remota por TLS.** O cluster não tinha nome em DNS. Toda a comunicação passou por loopback ou túnel SSH.
- **Mais de um host.** Foi um único nó, com um worker.
- **arm64 e macOS.** Só foram compilados.
- **Versões 0.1.22 e seguintes.** A 0.1.21 não apresentou incompatibilidade, então não as testei.
- **Carga e longa duração.** Cada roteiro dura de um a sete minutos.

## Repetir

Com um servidor igual, na ordem: [host-gate.sh](scripts/host-gate.sh) `before`, `apt-get install dkms linux-headers-$(uname -r)`, [host-gate.sh](scripts/host-gate.sh) `after`, `virtax-install up` com [cluster.toml](evidence/cluster.toml), [cluster-gate.sh](scripts/cluster-gate.sh), [sentinels.sh](scripts/sentinels.sh) `make`, `scripts/verify.py --authorized-live --tunnel`, [live-recovery.py](scripts/live-recovery.py), [live-faults.py](scripts/live-faults.py), [live-features.py](scripts/live-features.py), [live-reboot.sh](scripts/live-reboot.sh) e [sentinels.sh](scripts/sentinels.sh) `remove`. Os endereços em `cluster.toml` são os do servidor.

## Demonstração

[live-demo.cast](demo/live-demo.cast) é a gravação do terminal no cluster real, sem cortes, com [transcrição](demo/live-demo.txt). Toca com `asciinema play`. O [roteiro](scripts/demo.sh) só anuncia que a limpeza foi completa depois de comparar o inventário.
