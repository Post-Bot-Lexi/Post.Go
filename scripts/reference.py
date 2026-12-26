"""Offline parser benchmark. Use only a disposable copy of the pinned source."""
import ast, json, pathlib, re, sys, time, unicodedata, hashlib, resource
root=pathlib.Path(sys.argv[1])
def audit(event,args):
    if event.startswith(('socket.', 'subprocess.', 'os.system')): raise PermissionError(event)
sys.addaudithook(audit)
tree=ast.parse((root/'features/auto.py').read_text())
keep={'_plain_font','_normalise','_episode_number','_quality_text','_quality','_season_number'}
tree.body=[n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name in keep or isinstance(n,ast.Assign) and ast.unparse(n.targets[0])=='_SMALL_CAPS']
# Only explicit episodes are benchmarked. No fallback imports or application startup.
exec(compile(tree,'auto.py','exec'))
rows=[(f"🍿 ᴇᴘɪꜱᴏᴅᴇ - {e:02} (s2)\n🎬 Qᴜᴀʟɪᴛʏ - {q}ᴘ",e,str(q)) for _ in range(22) for e in range(1,13) for q in (480,720,1080)]
print(sys.version, hashlib.sha256('\n'.join(r[0] for r in rows).encode()).hexdigest())
for run in range(6):
    start=time.perf_counter_ns()
    cpu=time.process_time_ns()
    for s,e,q in rows:
        assert (_episode_number(s),_quality(s),_season_number(s))==(e,q,None)
    print(run,time.perf_counter_ns()-start,time.process_time_ns()-cpu,resource.getrusage(resource.RUSAGE_SELF).ru_maxrss)
