# MinhaNuvem ☁️

**Sua nuvem, no seu servidor.** Gerenciador de arquivos web self-hosted em um único binário (Go + Vue): navegue, envie, baixe, compartilhe e edite seus arquivos pelo navegador, sem depender de nenhum serviço de terceiros.

> *MinhaNuvem is a maintained fork of [File Browser](https://github.com/filebrowser/filebrowser), archived upstream on 2026-09-01. We keep it alive with security fixes and small UX improvements.*

## Origem

O MinhaNuvem é um fork mantido do [File Browser](https://github.com/filebrowser/filebrowser), criado por [Henrique Dias](https://hacdias.com/2026/07/28/filebrowser/). O projeto original foi arquivado em 1º de setembro de 2026, sem novas versões ou correções de segurança. Como usamos ele em produção, assumimos a manutenção: varredura semanal de CVEs públicos, correções aplicadas no fork e binário compilado a partir do código auditado.

Todo o crédito pela base é do projeto original e seus contribuidores. A licença continua [Apache-2.0](LICENSE).

## O que o fork já corrigiu

- **CVE-2026-90929** — upload que falha não apaga mais diretório recursivamente
- **CVE-2026-90928** — conversão de legendas (.srt/.ass) com limite de tamanho (anti-DoS de memória)
- **CVE-2026-90927** — WebSocket de comando com limite de leitura e checagem de permissão antes de ler
- **CVE-2026-90930** — regras de caminho reaplicadas no destino resolvido de symlinks
- **GHSA-8q5j-8wcr-8v2v** — download em arquivo (zip/tar) pula arquivos não-regulares em vez de travar
- **Logout revoga o token** no servidor (antes ele continuava válido até expirar)
- **Rate-limit de login** — 5 falhas por minuto por IP → `429` com `Retry-After`
- **Editor sem CDN** — o Ace é empacotado no build, nada de código de terceiro na página logada
- **Dependências atualizadas** — Go e frontend (60 vulnerabilidades do frontend → 0)
- **Feedback imediato de upload** — o card de escolha fecha na hora, o progresso aparece antes da preparação e a fila de envio é visível, mesmo com pastas gigantes

## Recursos

- Interface web responsiva, em português e vários outros idiomas
- Upload de arquivos e pastas inteiras, com retomada (TUS) e progresso em tempo real
- Download de pastas como zip/tar, compartilhamento por link
- Editor de texto e código embutido, pré-visualização de imagens, vídeo, áudio e PDF
- Usuários e permissões por pasta, escopo por usuário
- Binário único, sem banco de dados externo (BoltDB embutido)
- Funciona atrás de proxy reverso (Caddy, nginx) com HTTPS

## Instalação

### Compilar do código-fonte

Requer Go e Node/pnpm:

```bash
git clone https://github.com/minhaentrega-dev/minhanuvem.git
cd minhanuvem/frontend
pnpm install --frozen-lockfile
pnpm run build
cd ..
go build -o minhanuvem .
```

### Rodar

```bash
./minhanuvem -r /caminho/dos/arquivos -p 8080
```

Na primeira execução, configure o usuário administrador com `minhanuvem config` / `minhanuvem users` e troque qualquer senha padrão imediatamente.

## Segurança

- **Não exponha sem HTTPS e autenticação na frente.** Use um proxy reverso (Caddy/nginx) com TLS.
- Mantenha o cadastro de usuários (signup) desligado se o servidor for só seu.
- Desligue a execução de comandos (`exec`) se não precisar dela.
- Atualize com frequência: este fork recebe correções de CVE assim que são publicadas.

Encontrou uma vulnerabilidade? Abra uma issue no repositório (sem detalhes exploráveis) ou entre em contato com os mantenedores.

## Licença

[Apache-2.0](LICENSE), a mesma do projeto original.
