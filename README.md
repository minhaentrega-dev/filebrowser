<div align="center">

# ☁️ MinhaNuvem

### Sua nuvem, no seu servidor.

Gerenciador de arquivos web **self-hosted** em um único binário.<br>
Navegue, envie, baixe, compartilhe e edite seus arquivos pelo navegador —<br>
sem depender de nenhum serviço de terceiros.

<br>

[![Licença](https://img.shields.io/badge/licen%C3%A7a-Apache--2.0-blue?style=for-the-badge)](LICENSE)
[![Go](https://img.shields.io/badge/Go-backend-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://go.dev)
[![Vue](https://img.shields.io/badge/Vue-frontend-4FC08D?style=for-the-badge&logo=vuedotjs&logoColor=white)](https://vuejs.org)
[![Fork mantido](https://img.shields.io/badge/fork-mantido-orange?style=for-the-badge)](#origem)

<br>

[Recursos](#-recursos) · [Segurança](#-segurança) · [Instalação](#-instalação) · [Origem](#-origem)

</div>

---

## ✨ Recursos

| | |
|---|---|
| 📁 **Arquivos e pastas** | Upload de arquivos e pastas inteiras, com retomada (TUS) e progresso em tempo real |
| ⚡ **Feedback imediato** | O envio aparece na tela na hora, mesmo com pastas gigantes |
| 🔗 **Compartilhamento** | Links públicos para arquivos e pastas, download como zip/tar |
| ✏️ **Editor embutido** | Texto e código direto no navegador, sem carregar código de CDN |
| 🖼️ **Pré-visualização** | Imagens, vídeo, áudio e PDF |
| 🗑️ **Lixeira** | Apagar move para a lixeira (restaurável); exclusão permanente automática após o prazo configurado (7–90 dias, padrão 30) |
| 🔐 **Cofre pelo painel** | Montagem cifrada (rclone crypt) desbloqueada/trancada na própria tela, com auto-lock configurável e watchdog interno |
| 🗄️ **Vários provedores** | Conecte S3 (AWS/B2/R2/MinIO), SFTP, WebDAV, Google Drive, OneDrive, Dropbox, iCloud (experimental) ou pasta local — cada um vira uma pasta |
| 📥 **Importar de outros armazenamentos** | Traz arquivos/fotos de outro Storage Box, Drive, OneDrive, Dropbox, iCloud, S3 ou WebDAV pra dentro da MinhaNuvem, servidor→servidor, com progresso, pausa ao trancar e retomada |
| 👥 **Usuários e permissões** | Escopo e permissões por usuário e por pasta |
| 📦 **Binário único** | Sem banco de dados externo — BoltDB embutido |
| 🌐 **Multilíngue** | Interface em português e vários outros idiomas |

## 🔒 Segurança

Este fork existe porque o projeto original foi arquivado — e painel exposto sem correção de CVE é convite. O que já foi corrigido aqui:

| Correção | O que era |
|---|---|
| **CVE-2026-90929** | Upload que falha apagava diretório recursivamente |
| **CVE-2026-90928** | Legenda (.srt/.ass) carregava o arquivo inteiro na RAM (DoS) |
| **CVE-2026-90927** | WebSocket de comando lia mensagem sem limite (DoS) |
| **CVE-2026-90930** | Symlink dentro do escopo furava regras de caminho |
| **GHSA-8q5j-8wcr-8v2v** | Download em zip/tar travava para sempre em named pipe |
| **Logout revoga token** | Antes o token seguia válido até expirar |
| **Rate-limit de login** | 5 falhas/min por IP → `429` com `Retry-After` |
| **Editor sem CDN** | Nada de código de terceiro na página logada |
| **Dependências em dia** | Go e frontend atualizados (60 vulns → 0) |

> [!WARNING]
> **Não exponha sem HTTPS e autenticação na frente.** Use um proxy reverso (Caddy/nginx) com TLS, mantenha o cadastro de usuários desligado se o servidor for só seu e desligue a execução de comandos (`exec`) se não precisar dela.

Varredura de CVEs públicos roda **toda semana**; correções entram no fork assim que são publicadas.

## 🔐 Cofre e provedores

Com `--vaultStatePath` ligado, o próprio MinhaNuvem gerencia a montagem do cofre (rclone crypt sobre o provedor principal) e dos provedores conectados — sem SSH, sem script externo:

- **Desbloquear/trancar pelo painel**: cofre trancado mostra tela de desbloqueio; o admin digita a senha do cofre (rate-limit igual ao login). A senha nunca é gravada nem logada: dela deriva a chave que cifra as credenciais dos provedores, e a config do rclone em uso só existe em tmpfs, apagada ao trancar. Trancado = só ciphertext no provedor, mesmo com acesso ao servidor.
- **Auto-lock configurável** (padrão 30 min, até "nunca" com aviso), adiado enquanto houver envio/tarefa em andamento. Watchdog interno remonta sozinho se a montagem cair desbloqueada; se o servidor reiniciar, volta trancado pedindo a senha no painel.
- **Provedores** em Configurações → Cofre e provedores: S3 compatível, SFTP, WebDAV, Google Drive, OneDrive, Dropbox, iCloud (experimental) e pasta local, com teste de conexão antes de salvar. Cada provedor vira uma pasta na raiz, com criptografia rclone crypt opcional (padrão: cifrado, mesma senha do cofre; nas contas OAuth/iCloud o padrão é desligado pra não esconder os arquivos que já estão lá). Remover um provedor só desconecta — não apaga nada nele. Credenciais e tokens ficam cifrados com a senha do cofre e nunca voltam pra tela depois de salvos.
- **Importar** (menu lateral, admin): direção **conta externa → MinhaNuvem (cofre cifrado)** — o Storage Box do cofre é o destino e nunca aparece como origem. Conecte a origem na própria tela de importação (conexão temporária, descartada ao fim, ou marque "salvar pra reusar"), navegue e selecione arquivos/pastas, escolha a pasta destino e confirme. **Copiar** (padrão) mantém tudo na origem; **Mover** apaga cada item da origem só depois de copiar e verificar (contagem+bytes) no destino cifrado, com confirmação explícita do que será apagado — se a cópia/verificação de um item falhar, ele não é apagado. Roda no servidor como tarefa em segundo plano (progresso real, cancelar, repetir falhas, continua com a guia fechada e após restart, pulando o que já copiou). **Tudo que entra passa pelas regras de criptografia do cofre**: conteúdo e nomes cifrados (rclone crypt), sem arquivo temporário em claro; destino em provedor com crypt desligado é bloqueado. Se o cofre trancar no meio, a importação pausa e retoma no desbloqueio.
- **Conectar Google Drive/OneDrive/Dropbox**: crie um app OAuth seu (Google Cloud Console → credenciais OAuth; Azure → registro de aplicativo; Dropbox App Console → app) com redirect URI `https://SEU-DOMINIO/api/vault/oauth/callback`, cole client_id/client_secret no formulário do provedor e clique em conectar — ou cole o token gerado por `rclone authorize "drive"` (idem `onedrive`/`dropbox`) num computador com navegador. O token é renovado automaticamente.
- **iCloud (experimental)**: Apple ID + senha específica de app (appleid.apple.com). Limites reais do backend: o 2FA pode bloquear a primeira conexão, a sessão expira e pode pedir reconexão, e fotos do iCloud Fotos podem não aparecer como arquivos.

## 🚀 Instalação

### Compilar do código-fonte

Requer [Go](https://go.dev) e Node/pnpm:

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

Na primeira execução, configure o administrador com `minhanuvem config` / `minhanuvem users` e troque qualquer senha padrão imediatamente.

## 🌱 Origem

O MinhaNuvem é um fork mantido do [File Browser](https://github.com/filebrowser/filebrowser). O projeto original foi **arquivado em 1º de setembro de 2026**, sem novas versões ou correções de segurança.

Como usamos ele em produção, assumimos a manutenção: varredura semanal de CVEs, correções aplicadas no fork e binário compilado a partir do código auditado.

Todo o crédito pela base é do projeto original e de seus contribuidores. 🙏

> *MinhaNuvem is a maintained fork of File Browser, archived upstream on 2026-09-01. We keep it alive with security fixes and small UX improvements.*

## 📄 Licença

[Apache-2.0](LICENSE), a mesma do projeto original.

<div align="center">
<sub>Feito e mantido por <b>Fabricio Andrade</b> · Itabaiana, Sergipe 🇧🇷</sub>
</div>
