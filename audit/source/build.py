import json, re, sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
from findings import F
out = Path(sys.argv[2])
def tweak(i, k, a, b):
    f = next(x for x in F if x["id"] == i); assert a in f[k], (i, k, a); f[k] = f[k].replace(a, b)
tweak("F-02","title","causa substituição infinita da máquina","quebra o apply e planeja substituir a máquina")
tweak("F-02","impact","nunca converge: cada apply destrói e recria a máquina, perdendo","não converge: o apply falha e o seguinte destrói e recria a máquina, que volta a falhar pelo mesmo motivo (a repetição é dedução do código; medimos o primeiro apply e o plano seguinte). Perde-se")
tweak("F-03","impact","A documentação avisa, mas nada no código impede.","docs/resources.md pede para omitir esses campos no import, mas nada no código impede o erro.")
tweak("F-06","ev","O cliente oficial","O List único é documentado, o abandono precoce não. O cliente oficial")
tweak("F-09","impact","A documentação menciona o limite de forma indireta.","docs/resources.md diz que mudanças de energia ficam fora do ciclo do recurso, sem avisar que o plano sai limpo.")
order = {"BLOCKER":0,"HIGH":1,"MEDIUM":2,"LOW":3}
F.sort(key=lambda f: order[f["sev"]])
count = {s: sum(f["sev"]==s for f in F) for s in order}
COMMIT = "e610fb683164a11b5d91fffc85266fde5c92c27f"
json.dump({
 "project":"Virtax Declarative","audited_commit":COMMIT,"upstream":"Virtax v0.1.21 (defc4b89c7bf02fb8206424f1e828d8444fabe9f)",
 "audit_date":"2026-12-27","verdict":{"local":"APROVADO COM CORREÇÕES","live_infrastructure":"NÃO VALIDADO","live_procedure":"REPROVADO ATÉ CORRIGIR V-01, V-02 e V-03"},
 "counts":count,
 "findings":[{"id":f["id"],"severity":f["sev"],"area":f["area"],"title":f["title"],"evidence_status":f["status"],"locations":f["where"],
   "evidence":f["ev"],"impact":f["impact"],"reproduction":f["repro"],"recommendation":f["fix"]} for f in F]},
 open(out/"AUDIT-FINDINGS.json","w",encoding="utf-8",newline="\n"), ensure_ascii=False, indent=2)
def link(w):
    m = re.fullmatch(r"([\w./-]+\.(?:go|py|md|mod))(?::(\d+)(?:-(\d+))?)?", w)
    if not m: return w
    p,a,b = m.groups(); return f"[{w}](../{p}" + (f"#L{a}" + (f"-L{b}" if b else "") if a else "") + ")"
rows = "\n".join(f"| {f['id']} | {f['sev']} | {f['title']} | {f['status']} |" for f in F)
body = "\n".join(f"""### {f['id']} · {f['sev']} · {f['title']}

- **Local:** {', '.join(map(link, f['where']))}
- **Evidência ({f['status']}):** {f['ev']}
- **Impacto:** {f['impact']}
- **Reprodução:** {('`'+f['repro']+'`') if f['repro'].startswith(('AUDIT','go ','git ')) else f['repro']}
- **Correção:** {f['fix']}
""" for f in F)
t = Path(sys.argv[1], "report.tpl.md").read_text(encoding="utf-8")
t = t.replace("@@ROWS@@",rows).replace("@@BODY@@",body).replace("@@COUNT@@",", ".join(f"{v} {k}" for k,v in count.items()))
(out/"AUDIT-REPORT.md").write_text(t,encoding="utf-8",newline="\n")
print(count, len(F))
