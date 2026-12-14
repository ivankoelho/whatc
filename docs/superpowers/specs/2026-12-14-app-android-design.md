# App Android com telefone que toca fechado — design

Data: 2026-12-14 · Situação: etapa 0 **aprovada** (3 de 3 chamadas atendidas com a VoiceCorp;
ver `../spikes/android-phase0/README.md`). Etapa 1 (servidor)
implementada. Etapas 2 e 3 aguardam autorização.

## Objetivo

Instalar o whatc em celulares Android e receber ligações do ramal com o app fechado ou a tela
bloqueada. O acesso pelo navegador continua igual.

Decisão do dono do produto (2026-12-14): o telefone **precisa tocar com o app fechado**.

## O problema

Hoje o ramal só existe enquanto uma página mantém a conexão Verto aberta. Com o app fechado o
Android encerra essa conexão, e a central não tem para onde mandar a chamada. O FreeSWITCH não
envia aviso push por conta própria, e acordar o app para registrar de novo não garante receber
uma chamada que já começou a tocar.

## Proposta

O servidor do whatc fica conectado à central em nome do ramal e repassa a sinalização. A voz
continua indo direto do celular para a central; não passa pelo nosso servidor.

```text
central ──verto.invite──▶ servidor whatc ──push FCM──▶ celular toca
celular ──atender + SDP──▶ servidor whatc ──verto.answer──▶ central
celular ◀────────── voz (WebRTC) ──────────▶ central
```

1. A central chama; a sessão do servidor recebe `verto.invite` com o SDP.
2. O servidor guarda a oferta em memória e manda um push de alta prioridade, sem SDP nem
   credencial: só um identificador, o nome e o número.
3. O celular mostra a chamada em tela cheia, com Atender e Recusar, sem abrir a página.
4. Ao atender, o app abre, pega a oferta no servidor por requisição autenticada, gera a
   resposta e a devolve. O servidor envia `verto.answer`.
5. Se outro aparelho atender ou quem ligou desistir, um segundo push faz o celular parar de tocar.

### Regras

- Sessão no servidor só para ramais com celular cadastrado. Quem usa só o navegador não muda.
- O navegador continua registrado por conta própria; os dois tocam, e o histórico fica com um
  registro por chamada (já implementado).
- O servidor nunca atende sozinho, e só recusa (ocupado) uma segunda chamada durante outra, como
  já faz o navegador. Sem resposta do celular, a central decide o fim.
- Só o dono do ramal pode ler a oferta ou responder; a primeira resposta vale, as outras
  recebem 409. Depois de atendida, só o aparelho que atendeu pode desligar.
- Saída da conta, usuário inativo, ramal desligado ou aparelho removido: o push para e a
  sessão do servidor cai.
- A senha do ramal não chega ao celular: ligações feitas pelo app também passam pela sessão
  do servidor.
- Uma instância por ramal, com trava no Redis, para dois servidores não registrarem o mesmo.

### O que a etapa 1 entrega

| Rota | Uso |
|---|---|
| `POST /api/sip/devices` | O app se cadastra a cada abertura (`token`, `name`); até 5 aparelhos por pessoa |
| `DELETE /api/sip/devices/{id}` | Remove um aparelho; sair da conta também remove o daquela sessão |
| `GET /api/sip/offers/{call_id}?device_id=` | Oferta SDP da chamada que toca |
| `POST /api/sip/offers/{call_id}/answer` | `device_id` e `sdp`; o primeiro leva, os outros recebem 409 |
| `POST /api/sip/offers/{call_id}/hangup` | Recusa ou desliga |

Push: `incoming_call` (`call_id`, `caller_number`, `caller_name`) e `call_ended` (`call_id`,
`reason`). Liga com `[push] fcm_credentials_file`; sem isso nada muda no servidor.

Limites conhecidos, a resolver na etapa 2 ou no piloto:

- Ligações **feitas** pelo app ainda não passam pela sessão do servidor.
- Um celular sem abrir o app por mais tempo que a validade do login (7 dias por padrão) deixa de
  tocar até ser aberto: ele não teria como atender.
- As requisições do celular precisam chegar à instância que segura o ramal. Com mais de uma
  instância da API será preciso direcionar.
- Se a conexão cair enquanto toca, a chamada se perde no celular.
- `verto.attach` (a central devolver a mídia após reconectar) não é repassado ao celular.

### App

- Capacitor com as telas atuais, carregadas do servidor: uma correção no sistema vale no app
  sem reinstalar. Só a parte nativa exige APK novo.
- Plugin nativo pequeno: receber o push, notificação de chamada, tela cheia e serviço de
  ligação com microfone, iniciado depois que a pessoa atende (o Android bloqueia o microfone
  iniciado em segundo plano, mesmo com push de alta prioridade).
- Na primeira abertura, pede notificações, microfone e tela cheia, e orienta a liberar a
  economia de bateria.

### Distribuição

- APK assinado, baixado de um endereço nosso. A chave de assinatura é guardada fora do
  repositório; perdê-la impede atualizar o app instalado.
- O Google passou a exigir verificação de desenvolvedor no Brasil em 30/09/2026 para lojas
  participantes, com ampliação prevista para 2027. APK direto ainda instala, mas convém abrir a
  conta verificada antes de distribuir (documento de identidade e taxa, segundo as fontes).

## Etapas

| Etapa | Entrega | Critério para seguir |
|---|---|---|
| 0. Prova | Servidor registra um ramal de teste e outro aparelho atende a chamada com voz | Voz nos dois sentidos em 5 de 5 chamadas |
| 1. Servidor | Sessões, cadastro de aparelhos, push, atender, recusar, cancelar, testes | Testes e CI verdes |
| 2. App | APK com as telas atuais e a chamada nativa | Toca fechado e bloqueado em aparelhos reais |
| 3. Piloto | 2 ou 3 pessoas por uma semana | Pelo menos 95% das chamadas tocam em até 3 s |

A etapa 0 decide o projeto. Se a central recusar a resposta gerada em outro aparelho, a
alternativa é a VoiceCorp oferecer push próprio, ou o servidor passar a transportar a voz.

## Dependências do dono do produto

- Projeto no Firebase (gratuito para push) e a credencial dele no servidor.
- Um ramal só para testes e um celular Android, de preferência Samsung, Xiaomi ou Motorola,
  conforme o que a equipe usa.
- Pergunta à VoiceCorp: há limite de conexões Verto a partir de um mesmo IP, ou de registros
  simultâneos por ramal?
- Conta de desenvolvedor Android verificada, antes da etapa 3.

## Riscos

| Risco | Tratamento |
|---|---|
| Central limitar conexões vindas do IP do servidor | Confirmar com a VoiceCorp antes da etapa 1 |
| Fabricante matar o app e atrasar o push | Medir por aparelho no piloto; orientar a bateria |
| Atender demora: a página precisa abrir | Medir na etapa 2; se passar de 3 s, mídia nativa |
| Reinício do servidor durante o toque | Aquela chamada se perde no celular; sessões voltam sozinhas |
| 4G sem caminho direto para a voz | Servidor TURN: o telefone já usa os servidores ICE configurados no whatc |

## Fora de escopo

iPhone (exige conta Apple e outro mecanismo de push), espera, transferência, gravação e aviso
push de mensagens de conversa. Este último aproveita a mesma base e pode vir depois.

## Referências

- [Início de serviços em segundo plano](https://developer.android.com/develop/background-work/services/fgs/restrictions-bg-start)
- [Limites da tela cheia](https://source.android.com/docs/core/permissions/fsi-limits)
- [Prioridade das mensagens FCM](https://firebase.google.com/docs/cloud-messaging/android-message-priority)
- [Verificação de desenvolvedor](https://android-developers.googleblog.com/2026/06/android-developer-verification.html)
- [FreeSWITCH e celulares em repouso](https://sessiontalk.co.uk/blog/sip-push-notifications-asterisk-freeswitch)
