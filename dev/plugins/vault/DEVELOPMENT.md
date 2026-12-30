# Desenvolvimento do plugin `vault`

Para quem mexe no código. O manual de quem usa é o [`README.md`](README.md), e as regras para mudar o código estão no [`AGENTS.md`](AGENTS.md).

## Comandos

```sh
go test -race ./...       # testes, na pasta do plugin
make test                 # go test ./...
make release              # os binários em bin/ (linux e darwin, amd64 e arm64)
```

Na raiz do repositório, `make build` compila só para a sua máquina e `make validate` confere o manifest e a versão.

O manifest roda `run/<comando>.sh`, que executa `bin/vault-<os>-<arch>`. O `run/exec.sh` é o do `mb_run_command`. O `bin/` fica no `.gitignore`: os binários entram só no commit da tag, que o CI cria. Depois de mudar o Go, rode `make build`, porque uma pasta vinculada roda o binário de `bin/`.

O plugin precisa de um `mb` que conheça o `mb_run_command`. Um mais antigo ignora esta versão do plugin. O CI compila o `mb` da tag em `MB_CLI_REF`: ela precisa ter esse campo antes da primeira publicação.

O `dev/marketplace.yaml` põe o `vault` em destaque (`featured: true`), entre os comandos nativos na ajuda do `mb`. Um `mb` que não conhece esse campo recusa o `marketplace.yaml` inteiro, e o `install` e o `update` falham para todos os plugins dele. Antes de publicar, a tag em `MB_CLI_REF` e o `mb` das pessoas precisam ter o campo. O destaque só vale num marketplace registrado de uma organização da empresa: num vinculado, o plugin continua em PLUGINS.

## Testar sem mexer na sua máquina

Aponte `HOME` e as `XDG_*` para uma pasta temporária, copie o repositório para outra e rode `mb plugins marketplace link <cópia>/dev` com esse `HOME`. O `PATH` leva só o `mb`, o `mbkit`, os programas de que o teste precisa e um `op` falso: a cópia de `internal/onepassword/testdata/fake-op.sh` com o nome `op`. O comentário no começo do script diz como lhe dar valores, e `FAKE_OP` escolhe a falha.

Os testes de terminal usam um pseudoterminal e só rodam no Linux (`internal/executor/terminal_linux_test.go`).

## Antes de publicar

O plugin usa `mbkit store --secret --no-expiry`. Publique antes a versão do `mb` que traz esse comando e troque, no manifest, `mbkit` por `mbkit>=<essa versão>`. Sem isso, um `mbkit` antigo faz o plugin dizer que o cofre do sistema não está disponível.

## O que nunca foi testado

- Os segredos criptografados com o Keychain do macOS.
- O plugin rodando no macOS. Para ele há só a compilação e o `go vet`. Falta conferir, em especial, a volta das configurações do terminal depois de um Ctrl+C no `op`, e o id do projeto num disco que não diferencia maiúsculas quando a pasta é digitada com outra caixa.
- O `op` real, em qualquer sistema. Os testes usam o falso. Siga a conferência abaixo antes de publicar.

## Conferência com o 1Password real

Num terminal fora do VS Code, no Linux e no macOS, com o aplicativo aberto e a integração com o CLI ligada:

1. No `mb-cli`, rode `make build`. No terminal, ponha a pasta `bin/` dele no começo do `PATH`, para usar esse `mb` e o `mbkit` dele.
2. Neste repositório, rode `make link`. Isso vincula os marketplaces do repositório no seu `mb` de verdade, e `make unlink` desfaz.
3. Num repositório git qualquer: `mb vault new op-check --type personal`.
4. `mb vault set op-check X op://<cofre>/<item>/<campo>`, com uma referência que existe.
5. `mb run --vault op-check 'test -n "$X" && echo ok'`. Esperado: um desbloqueio, a linha `Waiting for 1Password...` enquanto ele espera, e depois só `ok`.
6. Bloqueie o 1Password, repita o passo 5 e tecle Ctrl+C enquanto ele espera. Esperado: `echo $?` mostra `130`, o terminal mostra o que você digita e `ok` não aparece.
7. Bloqueie de novo, repita o passo 5 e recuse o desbloqueio. Esperado: o erro do `op`, depois o do plugin, e código `1`.
8. Só no Linux, no terminal do VS Code, repita o passo 5. Se o `op` falhar, a mensagem precisa mandar usar um terminal fora do VS Code.
9. `mb vault remove op-check`.

## Arquivos

Na pasta de dados do plugin (`MB_PLUGIN_DATA`), com pastas `0700` e arquivos `0600`:

| Arquivo | O que guarda |
|---|---|
| `global/<vault>.yaml` | Vault global |
| `projects/<id>/<vault>.yaml` | Vault pessoal do projeto |
| `projects/<id>/default` | Nome do vault padrão |
| `projects/<id>/trust.json` | Hashes dos conteúdos aprovados de cada vault do time |
| `lock` | Trava dos vaults globais. Vazio |
| `projects/<id>/lock` | Trava dos vaults pessoais e do time, e do vault padrão. Vazio |
| `projects/<id>/trust.lock` | Trava do `trust.json`. Vazio |
| `key-id` | Identificação da chave dos segredos, que não é segredo. A chave fica no cofre do sistema, em `vault/key` do `mbkit store --secret` |
| `key.lock` | Trava da criação da chave. Vazio |
| `.edit-*/<vault>.yaml`, ao lado do vault (no do time, em `.mb/vaults/`, com um `.gitignore`) | Cópia aberta no editor. Fica se o texto não foi gravado |

O `<id>` é o nome da pasta do repositório mais um hash do caminho da pasta git comum. Por isso as worktrees têm o mesmo id, e mudar o repositório de lugar muda o id. Fora do git, o nome e o caminho são os da pasta do projeto. Por isso um `git init` também muda o id.

## Decisões

### Projeto

- `GIT_DIR`, `GIT_WORK_TREE` e `GIT_COMMON_DIR` herdados são ignorados: dentro de um hook do git, eles trocariam o projeto.
- O `safe.bareRepository=explicit` impede que uma pasta commitada com cara de repositório bare escolha a raiz. Um git anterior ao 2.38 o ignora.
- Sem o `git` e com um `.git` acima, o plugin falha em vez de adivinhar: o id seria outro, e com ele os vaults.
- Dentro de `.git/` ou de um repositório bare, o plugin falha com o erro do git.
- Um arquivo `.git` que aponta para outro repositório assume o id dele. O `git clone` nunca entrega um arquivo desses.

### Arquivos de vault

- O YAML é lido nó a nó, e não num struct: os erros da biblioteca citam trechos do arquivo, que podem ser segredos.
- O `set` e o `unset` editam a árvore do YAML para manter comentários e ordem, e releem o resultado antes de gravar. Se outro valor mudaria, recusam. Linhas em branco e recuo se perdem: um editor de texto do YAML não vale o custo.
- Link simbólico em `.mb/vaults` é recusado, porque o repositório escolheria um arquivo da pessoa. Um vault pessoal ou global que é um link é seguido na leitura e vira arquivo comum na gravação.
- Quem lê, muda e grava segura uma trava (`flock`) do começo ao fim: sem ela, dois `set` ao mesmo tempo perdiam uma variável, os dois com sucesso. A trava some com o processo, mesmo num `kill -9`, e o arquivo dela fica: apagá-lo deixaria dois processos com travas diferentes de mesmo nome.
- A trava nunca é segurada com uma pergunta ou o editor aberto. O comando pergunta, trava e lê de novo. O `set` e o `unset` aplicam a mudança ao que acabaram de ler, e o `edit` recusa se o arquivo mudou.
- A trava do time fica na pasta privada do projeto, e não no repositório. Ela não segura um `git checkout`.
- O `trust.json` tem uma trava própria, porque quem grava um vault do time já segura a do projeto. A ordem é sempre essa, então uma não espera a outra para sempre.
- O `edit` abre uma cópia numa pasta própria ao lado do vault, para que os backups do editor sumam junto. A pasta fica quando o texto mudou e não foi gravado, menos se a pessoa respondeu não. No time, ela tem um `.gitignore`.
- O `edit` roda o editor por `exec env $EDITOR`, para o Ctrl+C chegar ao editor e não a um shell no meio. Um operador de shell na `EDITOR` abriria o editor sem o arquivo, ou mostraria o vault na tela, e por isso é recusado. O `$'...'` também: os shells não concordam sobre onde ele termina.
- O `mb` exporta toda flag, vazia quando não veio. O plugin não distingue `--from-file ""` de nenhuma flag, e cria o vault vazio.

### Segredos criptografados

- O cofre do sistema guarda uma chave só, e o arquivo guarda os segredos criptografados. Com um item do cofre para cada segredo, o `mb plugins remove --purge`, que apaga a pasta sem chamar o plugin, deixaria todos órfãos lá, e o arquivo e o cofre poderiam discordar.
- AES-256-GCM com nonce aleatório, da stdlib. O tipo do vault, o nome dele e o da variável são autenticados com o valor: copiado para outro lugar, ele não abre. O projeto fica fora, para a pasta poder mudar de lugar.
- O valor leva a identificação da chave, para o erro separar uma chave trocada de um valor alterado.
- O `mbkit store get` sai com `1` quando não há valor e quando falha, e só a falha tem mensagem. O plugin o chama sem `MB_VERBOSE`, que também escreveria em stderr. Na dúvida é falha: tomar um cofre bloqueado por vazio trocaria a chave.
- O `key-id` diz que já houve uma chave. Se ela não está mais no cofre, criar outra pede um sim, porque os segredos antigos não abrem com a nova.
- A chave é lida de novo depois de gravada, antes de criptografar qualquer coisa.
- A `key.lock` é segurada enquanto o sistema pede para abrir o cofre: outro comando só abriria uma segunda janela. As travas dos vaults continuam livres.
- O `mb run` abre os segredos depois de somar o `--env-file` e o `--env`: um valor substituído não precisa da chave.
- Um vault do time com `enc:v1:` é recusado: ninguém mais o abriria.

### Aprovação

- O hash é do conteúdo, e os antigos continuam valendo: worktrees podem ter versões diferentes do arquivo.
- São aprovados os mesmos bytes que foram lidos, e não o arquivo, que pode mudar durante a pergunta.
- Não há lista de variáveis perigosas: ela nunca estaria completa. A tabela mostra os caracteres de controle escapados e avisa quais valores estão mascarados, porque a máscara também esconderia um comando ao lado de uma senha.
- Com stderr redirecionado, a pergunta iria para o terminal e a tabela para o arquivo. O plugin recusa.

### Execução

- O plugin dá lugar ao comando com `syscall.Exec`: terminal, sinais e código de saída são os do comando.
- O `PATH` é o de `MB_RUN_PATH`, porque o `mb` põe a própria pasta na frente do `PATH` de um plugin, e ela venceria a de um virtualenv.
- As variáveis que o `mb` criou para o plugin saem do ambiente. `MB_PLUGINS_DEV` fica, porque é escolha da pessoa, e `MB_VERBOSE`, `MB_QUIET` e `MB_NO_INTERACTIVE` também chegam ao comando.
- `MB_RUN_ID` e `MB_LOG_FILE` chegam ao comando de propósito: um `mb` chamado por ele grava no mesmo log.
- O limite do README sobre nomes como `a.b` vem do `run/exec.sh`: o `dash` só repassa variáveis cujo nome é um identificador de shell.
- `126` também é o código de uma falha antes de o vault ser conhecido, como a falta do `git` ou um erro dele.

### 1Password

- `op run` em volta do comando da pessoa mascararia a saída dele. Por isso o plugin roda `op run --no-masking [--account <conta>] -- <ele mesmo> __refs`, uma vez por conta. O `__refs` imprime as variáveis `MB_VAULT_REF_*`, que o plugin lê por um pipe. Nesse instante os valores estão no ambiente desse processo, que só o mesmo usuário e o root leem.
- O `op` é procurado só nas pastas absolutas do `PATH`: uma relativa rodaria um `op` do repositório.
- O `op` recebe o ambiente da pessoa sem as variáveis com `op://`, que ele também leria, e sem `MB_FLAG_*`, que tem o valor de `--env`.
- O `op` fica no grupo de processos do plugin, porque em outro não leria o terminal nem receberia o Ctrl+C.
- Quando a entrada é um pipe, os dados são do comando. O `op` recebe o `/dev/tty`, senão os tomaria por uma senha. Sem terminal ou com `MB_NO_INTERACTIVE=1`, a entrada dele é vazia.
- O plugin devolve ao terminal as configurações de antes, porque um `op` interrompido deixa o eco desligado.
- A linha `Waiting for 1Password...` é do plugin, e não do `mbkit ui spin`, que toma o teclado e guarda a saída: o `op` não poderia pedir a senha. Ela para enquanto o eco está desligado, e o que o `op` escreve sai depois dela, na mesma linha.
- Uma resposta com um valor a menos, um a mais ou ainda com `op://` é falha: o comando nunca roda com variáveis faltando.
