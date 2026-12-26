"""Generate static indexes without importing the Python application."""
from pathlib import Path
import ast, csv, sys
root=Path(sys.argv[1])
def write(name,columns,rows):
    with open('docs/'+name+'.tsv','w') as f:
        w=csv.writer(f,delimiter='\t',lineterminator='\n')
        w.writerow(columns.split())
        w.writerows(rows)
cases=[];symbols=[];env=[];routes=[]
covered={
'test_season_parser_accepts_small_caps_and_leading_zero':'TestMetadata',
'test_episode_parser_accepts_unicode_bold_and_small_caps':'TestMetadata',
'test_quality_parser_prefers_quality_field_and_rejects_ambiguity':'TestMetadata',
'test_season_s01e395_shorthand_is_supported':'TestMetadata',
}
recovery={
'test_repeat_auto_restarts_only_unfinished_input':'TestRepeatAuto',
'test_auto_startup_only_recovers_previous_boot_draft':'TestAutoBoot',
'test_auto_failed_fresh_prompt_preserves_range':'TestAutoFailedFreshPrompt',
'test_auto_repeat_keeps_queued_task_and_resets_only_next_range':'TestAutoQueueRepeat',
}
for path in sorted(root.rglob('*.py')):
    rel=str(path.relative_to(root))
    tree=ast.parse(path.read_text())
    for n in ast.walk(tree):
        if isinstance(n,(ast.FunctionDef,ast.AsyncFunctionDef)):
            if rel.startswith('tests/'):
                if n.name.startswith('test_'):
                    target=covered.get(n.name,'') if path.name=='test_auto.py' else recovery.get(n.name,'') if path.name=='test_auto_settings.py' else ''
                    cases.append([rel,n.lineno,n.name,target,'mapped' if target else 'unreviewed'])
                continue
            if path.stem in ('alarm_clock','widget'):continue
            symbols.append([rel,n.lineno,n.name,','.join(p.arg for p in n.args.args)])
            for dec in n.decorator_list:
                if isinstance(dec,ast.Call) and ast.unparse(dec.func) in ('app.get','app.post'):
                    route=ast.literal_eval(dec.args[0])
                    routes.append([route,ast.unparse(dec.func)[4:],n.name,'excluded' if 'alarm' in route else 'server.Routes'])
        if isinstance(n,ast.Call) and ast.unparse(n.func) in ('os.getenv','os.environ.get') and not rel.startswith(('tests/','scripts/')):
            env.append([rel,n.lineno,ast.unparse(n.args[0])])
write('source-tests','file line case Go status',cases)
write('symbols','file line function parameters',symbols)
write('routes','route method Python Go',routes)
write('lookups','file line key',env)
