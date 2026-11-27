# Reprodução em ambiente isolado

A baseline foi registrada da árvore fonte, que não tinha metadados Git. A lista de cópia incluiu código Go, dependências, testes e recursos estáticos do painel. A baseline exclui arquivos de credenciais, estados, bancos, logs, executáveis e artefatos de operação.

Execute os comandos na raiz do repositório de revisão. São necessários Go 1.26, Python 3, Bash, Git, gzip e sha256sum.

```bash
bash audit/verify.sh baseline
bash audit/verify.sh regressions
bash audit/verify.sh risk
bash audit/verify.sh accounting
bash audit/verify.sh suite
go test -v -race ./internal/backtest/...
go vet ./...
bash audit/verify.sh study
python3 audit/summarize.py audit/final-results.json.gz
```

Os replays de regressão iniciam um servidor HTTP local para uma carteira temporária. Na baseline, sucesso significa reproduzir o defeito. O replay corrigido confirma a saída a 89,98 com tick de 0,01 e risco ao stop de US$ 0,749561, incluindo taxas e slippage, na conta de US$ 100. Também verifica duas sincronizações concorrentes, recuperação da notificação persistida e confirmação sem reemissão.

O estudo lê dados versionados. Sua verificação compara o gzip regenerado byte a byte. A coleta pública original é reexecutável com os comandos abaixo em um destino separado. Respostas da corretora, janelas de retenção, catálogos, arquivos reprocessados e hashes podem mudar após a coleta. Preserve os arquivos congelados como referência.

```bash
PYTHONDONTWRITEBYTECODE=1 python3 audit/fetch_okx.py /tmp/paper-study-review/data
PYTHONDONTWRITEBYTECODE=1 python3 audit/fetch_marks.py /tmp/paper-study-review/marks
PYTHONDONTWRITEBYTECODE=1 python3 audit/fetch_protection.py /tmp/paper-study-review/protection
PYTHONDONTWRITEBYTECODE=1 python3 audit/fetch_spreads.py /tmp/paper-study-review/spreads.json
```

## Premissas para revisão

- Limites de risco ao stop em fração do patrimônio de 0,75% por posição e ativo, 1,50% por grupo correlacionado, 2,25% por classe e 3% global. A classificação de correlação é fixa por cripto, ações americanas e ouro. Não é uma matriz estimada.
- Teto efetivo de margem de 35%, sujeito à configuração e ao regime. Redução de risco a partir de 2,1% de drawdown diário e bloqueio persistente a 3%. O bloqueio é do simulador e encerra posições com cotação fresca.
- ATR de 2% do preço como referência de dimensionamento. Kelly até 0,25 da estimativa após 30 resultados não nulos do mesmo ativo, período e estratégia, com ganhos e perdas observados. Os resultados anteriores usam caixa líquido e incluem funding conhecido.
- O simulador modela compra e venda sobre o melhor preço disponível com slippage conservador e arredondamento de tick. O estudo não mede fila, probabilidade de execução post-only ou impacto por profundidade. O teto de risco estima a perda antes de gaps. Uma execução através do stop pode ultrapassá-lo.
- O cálculo de preço, quantidade, taxa, PnL e caixa usa decimal. Campos JSON numéricos continuam pela interface legada Go para compatibilidade. A reconciliação mostra diferenças de caixa e margem com resolução de oito casas decimais.
- O painel Go lê o mesmo histórico da CLI. Os livros precisam usar o mesmo estado unificado para que a trava e os limites sejam comuns. O coletor atualiza cotações a cada 30 segundos, e a carteira protege posições quando `papertrade sync` é chamado. A cadência de invocação externa continua sendo responsabilidade do consumidor.
- O funding PAPER recupera os últimos eventos observáveis na janela de 48h com marca confirmada. O estudo usa marcas de 1h na fronteira de cada liquidação. Uma indisponibilidade maior pode exigir extrato externo para recuperar o histórico anterior.
- Os scripts de validação não rodam o serviço operacional. Para etapas de migração, ajuste ou confirmação, use os comandos e as condições em [MIGRACAO.md](MIGRACAO.md).

## Revisão das duas carteiras e do consumidor

```bash
bash audit/verify.sh delivery
bash audit/verify.sh topology
```

O primeiro comando executa as duas entradas PAPER com arquivos temporários, rejeita origens duplicadas e comprova que divergências por origem mantêm o bloqueio mesmo com soma zero. Também simula falha de transporte e encerra o processo entre o recibo durável e o ACK. O segundo recompila o estudo comparativo e confere o resultado congelado byte a byte. Consulte [REVISAO-TOPOLOGIA.md](REVISAO-TOPOLOGIA.md).
