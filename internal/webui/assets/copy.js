// Same-origin enhancement only; no credentials are stored or transmitted.
document.addEventListener("click", async (event) => {
  const button=event.target.closest("[data-copy-target]");
  if(!button)return;
  const target=document.getElementById(button.dataset.copyTarget);
  const status=document.querySelector("[data-copy-status]");
  if(!target)return;
  const value=target.value ?? target.textContent;
  if(!value)return;
  try { await navigator.clipboard.writeText(value); if(status)status.textContent="已复制"; }
  catch {
    if(target instanceof HTMLTextAreaElement){target.focus();target.select();}
    else {const range=document.createRange();range.selectNodeContents(target);const selection=getSelection();selection.removeAllRanges();selection.addRange(range);}
    if(status)status.textContent="已选中文本，请手动复制。";
  }
});
window.addEventListener("pagehide",()=>{document.querySelectorAll("[data-secret]").forEach(el=>{el.value="";el.textContent="";});});
window.addEventListener("pageshow",e=>{if(e.persisted)document.querySelectorAll("[data-secret]").forEach(el=>{el.value="";el.textContent="";});});

// Local presentation preferences only. No auth or device state is stored here.
const themeMedia=matchMedia("(prefers-color-scheme: dark)");
let preference="system";
try { preference=localStorage.getItem("cloudpiercer-theme")||"system"; } catch {}
function applyTheme(){
  document.documentElement.dataset.theme=preference==="system"?(themeMedia.matches?"dark":"light"):preference;
  document.querySelectorAll("[data-theme-choice]").forEach(el=>el.setAttribute("aria-pressed",String(el.dataset.themeChoice===preference)));
}
applyTheme();themeMedia.addEventListener("change",applyTheme);
document.addEventListener("click",e=>{
  const toggle=e.target.closest("[data-theme-toggle],[data-theme-choice]");
  if(toggle){preference=toggle.dataset.themeChoice|| (document.documentElement.dataset.theme==="dark"?"light":"dark");try{localStorage.setItem("cloudpiercer-theme",preference)}catch{}applyTheme();}
  const tab=e.target.closest("[data-tab]");
  if(tab){const tabs=tab.closest(".cp-tabs");tabs.querySelectorAll("[data-tab]").forEach(el=>el.setAttribute("aria-selected",String(el===tab)));tabs.querySelectorAll("[data-tab-panel]").forEach(el=>el.hidden=el.dataset.tabPanel!==tab.dataset.tab);}
  const filter=e.target.closest("[data-filter]");
  if(filter){document.querySelectorAll("[data-filter]").forEach(el=>el.setAttribute("aria-pressed",String(el===filter)));let shown=0;const rows=document.querySelectorAll("[data-auth-kind]");rows.forEach(el=>{el.hidden=filter.dataset.filter!=="all"&&el.dataset.authKind!==filter.dataset.filter;if(!el.hidden)shown++;});const empty=document.getElementById("filter-empty");if(empty)empty.hidden=shown>0||!rows.length;}
});
