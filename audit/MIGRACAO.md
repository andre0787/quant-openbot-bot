# Migração PAPER e conferência de caixa

Faça a migração em arquivos de teste ou cópias anonimizadas. Informe `--state` em todos os comandos de revisão. O caminho padrão da CLI pode apontar para uma carteira existente.

1. Abra cada cópia com `quant-cli papertrade history --state arquivo.json`. O comando lê os encerramentos, parciais, eventos de caixa e a reconciliação sem gravar. Registre caixa, margem, capital inicial, posições e divergências.
2. Um JSON sem `schema_version` é interpretado como legado. As chaves conhecidas das estratégias são normalizadas, o candle de entrada é inferido pelo horário e pelo período e o relatório diário antigo é preservado em `legacy_daily`. A primeira gravação usa a versão 1. Encerramentos anteriores conservam o PnL informado. Taxas e parciais ausentes continuam sem lançamento próprio. O funding anterior à migração de posição aberta fica fora da aplicação automática.
3. Quando houver dois livros com **capital comprovadamente independente**, crie um novo destino. O comando recusa arquivo de destino existente, origens duplicadas e notificações ainda pendentes nas origens.

   ```bash
   quant-cli papertrade migrate --state carteira-unificada.json \
     --sources directional=direcional-copia.json,eth=eth-copia.json \
     --disjoint-capital
   ```

4. Compare a soma do capital e das margens, o histórico por livro e as divergências antes e depois. As posições existentes do mesmo ativo são preservadas com identificadores distintos, incluindo ETH. Uma nova entrada fica bloqueada enquanto houver posição daquele ativo. Os dois livros precisam apontar para **o mesmo** `--state` para compartilhar a trava e os limites. Estados de um mesmo capital exigem reconciliação documental antes de consolidar.
5. Reabra com `history` e `status --json`. Os campos de reconciliação mostram o caixa observado menos o caixa calculado de capital inicial, saídas líquidas, funding, ajustes, capital delta-neutral e margem aberta. Taxas conhecidas já integram o PnL líquido das saídas. A diferença histórica comunicada de US$ 9,52 permanece sem causa atribuída. A fixture com diferença de −US$ 9,52 é sintética. Cada origem divergente mantém o bloqueio, inclusive se o caixa agregado fechar por compensação. A CLI e o painel exibem os saldos por origem. O arquivo de destino é criado sem sobrescrever um arquivo existente.

`papertrade adjust --state arquivo.json --id ID --amount VALOR --reason COMPROVANTE` registra uma nova movimentação de caixa comprovada. Repetir o mesmo identificador e os mesmos dados preserva uma movimentação. Uma movimentação nova não explica uma divergência anterior.

`papertrade outbox --state arquivo.json` lista notificações persistidas com identificadores. Após o consumidor confirmar a entrega, `papertrade ack --state arquivo.json --id ID` retira a pendência. O modo opt-in `sync --json --retry-pending` retorna os pendentes com o mesmo ID até o ACK. O formato de texto e a opção JSON sem esse modo continuam retornando só eventos novos. Se o feed falhar, `outbox` permanece disponível para retomar a entrega. `sync --daily` cria uma notificação por data UTC. Nenhum Telegram é chamado por esses comandos.

Para reversão da migração, descarte a cópia nova segundo a política de retenção e retome a partir das cópias originais. A versão anterior do programa não deve gravar sobre o esquema novo.

## Consumidor de referência

`audit/consume_outbox.py --cli BINARIO --state ARQUIVO --book NOME --receipts RECIBOS.sqlite` usa um destinatário simulado local, com transação SQLite e chave única por livro e ID do evento. O ACK ocorre após o commit do recibo. Em uma repetição, o destinatário confirma a existência do mesmo recibo. Use o mesmo identificador lógico de livro após reinício e nomes diferentes para estados independentes.

O teste comprova entrega idempotente no destinatário simulado, inclusive após interrupção entre entrega e ACK. No transporte externo, a fila oferece novas tentativas até o ACK. Uma entrega efetivamente única depende de deduplicação persistente pelo destinatário ou de suporte a chave idempotente no transporte. Um remetente que recebe confirmação ambígua pode reenviar. A referência usa arquivos temporários nos testes e não integra a rotina ativa.
