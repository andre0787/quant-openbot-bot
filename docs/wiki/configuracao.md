# Configuração

`internal/config/config.go:Load` lê variáveis do ambiente; `.env.example` é um exemplo, não um arquivo carregado automaticamente pelo código.

| Variável | Padrão | Limite ou observação |
| --- | --- | --- |
| `PORT` | 8080 | Inteiro positivo até 65535. |
| `DB_PATH` | `./quant.db` | Caminho do SQLite. |
| `SYMBOL` | `BTC-USDC` | Símbolo; os formatos por modo constam em `.env.example`. |
| `INITIAL_EQUITY` | 1000 | Número positivo finito. |
| `MAX_LEVERAGE` | 3 | Limitado a 5. |
| `MAX_RISK_PCT` | 0.75 | Limitado a 0,75. |
| `MAX_DAILY_DD_PCT` | 3 | Limitado a 3. |
| `MAX_MARGIN_ALLOCATION_PCT` | 25 | Limitado a 25. |
| `MAX_TREND_MARGIN_PCT` | 18 | Limitado a 18. |
| `MAX_DCA_MARGIN_PCT` | 7 | Limitado a 7. |
| `EXECUTION_MODE` | `paper` | Também aceita `okx-demo` e `lighter-testnet`. |
| `VENUE_EXECUTION_CONFIRM` | vazio | Deve coincidir com o modo autenticado. |
| `VENUE_CREDENTIALS_FILE` | vazio | Obrigatório em modo autenticado; arquivo privado. |
| `EXECUTION_TIMEOUT_SECONDS` | 12 | Positivo, limitado a 60. |
| `OPENBOT_WEBHOOK_URL` | vazio | Habilita o notifier do engine. |
| `OPENBOT_WEBHOOK_SECRET_FILE` | vazio | Arquivo privado obrigatório quando o webhook é habilitado. |

Valores numéricos inválidos, não finitos ou não positivos geram erro; valores acima dos tetos são limitados pelo carregador. O exemplo define `MAX_RISK_PCT=1`, mas o carregador limita esse valor a 0,75. As constantes e demais políticas de risco devem ser consultadas no código.
