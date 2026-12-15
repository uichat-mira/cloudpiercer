import os,subprocess,time,csv,sys
env={**os.environ,"CP_REL018_HEAVY":"1","CP_DC_ORACLE":"1"}
for key in ("CP_DC_CHECKOUT","CP_DC_NODE","CP_PROVIDER_TEST_BIN"):
    if not env.get(key): raise SystemExit("missing "+key)
for side in ["native","upstream"]:
    for run in range(3):
        prefix=f"/tmp/rel018-tree-{side}-{run+1}"
        with open(prefix+".log","w") as log,open(prefix+".csv","w") as raw:
            p=subprocess.Popen([env["CP_PROVIDER_TEST_BIN"],"-test.v","-test.run",f"^TestREL018HighHitResources$/{side}$"],env=env,stdout=log,stderr=subprocess.STDOUT)
            t0=time.monotonic()
            w=csv.writer(raw,lineterminator="\n");w.writerow(["elapsed_ms","test_rss_kib","descendant_rss_kib","total_rss_kib","descendants"])
            peak=child_peak=0;samples=0
            while p.poll() is None:
                data=subprocess.check_output(["ps","-axo","pid=,ppid=,rss=,comm="],text=True)
                rows={}
                for line in data.splitlines():
                    a=line.split(None,3)
                    if len(a)==4:
                        try: rows[int(a[0])]=(int(a[1]),int(a[2]),a[3])
                        except ValueError: pass
                ids={p.pid}
                while True:
                    new={pid for pid,(parent,_,_) in rows.items() if parent in ids}
                    if new<=ids: break
                    ids|=new
                parent=rows.get(p.pid,(0,0,""))[1]
                children=sum(rows[i][1] for i in ids-{p.pid} if i in rows)
                total=parent+children
                w.writerow([round((time.monotonic()-t0)*1000,1),parent,children,total,";".join(os.path.basename(rows[i][2]) for i in sorted(ids-{p.pid}) if i in rows)])
                peak=max(peak,total);child_peak=max(child_peak,children);samples+=1
                time.sleep(0.02)
            if p.returncode: raise SystemExit(f"FAILED {prefix} exit={p.returncode}")
            print(side,run+1,"peak_tree_KiB",peak,"peak_children_KiB",child_peak,"samples",samples,flush=True)
