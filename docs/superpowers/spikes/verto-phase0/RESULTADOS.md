# Softphone — fase 0: resultados (VoiceCorp, Verto)

Data: 2026-12-13 · Provedor: VoiceCorp (FreeSWITCH/mod_verto) · Executor: dono do
ramal, com `index.html` desta pasta · Servidor: `wss://voicehubatc.voicecorp.com.br:8082`

| Teste | Conclusão | Evidência / o que falta |
|---|---|---|
| T1 Registro | **validado** | `logged in` + `verto.clientReady`; sessão aberta por mais de 8 min |
| T2 Saída para número externo | **inconclusivo** | A central abre a mídia e encerra em menos de 1 s (`NORMAL_CLEARING`), sem atendimento. Falta comparar com softphone comum e ouvir o suporte |
| T2b Saída para ramal | **validado** | Atendida e encerrada; relato do executor |
| T3 Entrada | **inconclusivo** | Atender validado (ramal → ramal). Faltam recusar, deixar tocar e chamada vinda de número externo |
| T4 Áudio e codecs | **inconclusivo** | PCMU; 326 pacotes recebidos e 331 enviados em cerca de 6,7 s. Falta o executor confirmar que os dois lados se ouviram |
| T5 DTMF, T6 Espera, T7/T8 Transferência | não testados | Só o envio dos comandos foi conferido, com servidor simulado |
| T9 ICE | **inconclusivo** | Par `srflx`/`host` em uma rede, sem TURN. Faltam outras redes |
| T10 Suspensão, T11 Várias abas | não testados | Ajustam parâmetros; não bloqueiam a fase 1 |
| G1–G4 Gravação e CDR | não testados | Dependem de API da VoiceCorp |

## Achados para a implementação

- O protocolo é o Verto (JSON-RPC sobre WSS), não SIP sobre WSS. JsSIP não serve.
- Não há trickle ICE: o SDP só sai com os candidatos dentro. Esperar o fim da
  coleta atrasou o atendimento em cerca de 3 s; o produto deve enviar assim que
  houver candidato `srflx`, com limite curto.
- O método `echo` é negado pelo servidor.
- `verto.clientReady` traz `reattached_sessions`; a retomada não foi testada.
- Codecs oferecidos pelo provedor (informado em 2026-12-13): PCMU, PCMA e G729.
  O navegador já negocia os dois primeiros; nada a configurar.
