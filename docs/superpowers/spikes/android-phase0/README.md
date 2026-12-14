# App Android — fase 0

Prova que uma chamada oferecida pela central a uma sessão Verto mantida pelo servidor pode ser
atendida por outro aparelho. Código descartável, fora do build normal (tag `spike`).

```sh
go run -tags spike ./docs/superpowers/spikes/android-phase0 -config config.toml   # ramal cadastrado no whatc
go run -tags spike ./docs/superpowers/spikes/android-phase0 -fake                 # central simulada
```

Abrir `http://localhost:8101` no Chrome, conectar e ligar para o ramal. A senha sai do banco,
não aparece na página nem no log. As medidas vão para `results.jsonl`, sem números nem nomes.

## Critério

Voz nos dois sentidos em 5 de 5 chamadas, pelo menos uma com 6 s de demora para acordar.

## Resultados

| Data | Central | Resultado |
|---|---|---|
| 2026-12-14 | simulada (WebRTC real, PCMU) | 2 de 2 com mídia nos dois sentidos, uma com 6 s de demora; recusa e queda da sessão corretas |
| 2026-12-14 | VoiceCorp | **3 de 3 atendidas com voz nos dois sentidos** (relato do dono do ramal), com demora de 3, 6 e 6 s; conexão em 343 a 2214 ms. Uma quarta chamada não foi atendida: o navegador negou o microfone. Chegaram 4 chamadas, abaixo do critério de 5. **O dono do produto aceitou as 3 e aprovou a prova em 2026-12-14** |

Não coberto: celular físico, rede 4G, push, servidor em outro IP que não o do aparelho.

## Aprendido

Quem perde a disputa para atender não pode desligar: na primeira versão o segundo aparelho
derrubava a chamada do primeiro. O atendimento precisa ter dono, e só ele encerra.
