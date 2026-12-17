// Same-origin enhancement only; no credentials are stored or transmitted.
let apiCopyTimer;
document.addEventListener("click", async (event) => {
  const button=event.target.closest("[data-copy-target]");
  if(!button)return;
  const target=document.getElementById(button.dataset.copyTarget);
  const status=button.closest("[popover]")?.querySelector("[data-copy-status]") ?? document.querySelector("[data-copy-status]");
  if(!target)return;
  const value=target.value ?? target.textContent;
  if(!value)return;
  try { await navigator.clipboard.writeText(value); if(status)status.textContent="已复制"; }
  catch {
    if(target instanceof HTMLTextAreaElement){target.focus();target.select();}
    else {const range=document.createRange();range.selectNodeContents(target);const selection=getSelection();selection.removeAllRanges();selection.addRange(range);}
    if(status)status.textContent="已选中文本，请手动复制。";
  }
  if(status?.classList.contains("api-feedback")){
    clearTimeout(apiCopyTimer);
    apiCopyTimer=setTimeout(()=>{status.textContent="";},2400);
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
  document.querySelectorAll("[data-theme-select]").forEach(el=>el.value=preference);
}
function chooseTheme(value){
  preference=value;
  try{localStorage.setItem("cloudpiercer-theme",preference)}catch{}
  applyTheme();
}
applyTheme();themeMedia.addEventListener("change",applyTheme);
document.addEventListener("change",e=>{
  if(e.target.matches("[data-theme-select]"))chooseTheme(e.target.value);
});
document.addEventListener("click",e=>{
  const toggle=e.target.closest("[data-theme-toggle]");
  if(toggle)chooseTheme(document.documentElement.dataset.theme==="dark"?"light":"dark");
  const filter=e.target.closest("[data-filter]");
  if(filter){document.querySelectorAll("[data-filter]").forEach(el=>el.setAttribute("aria-pressed",String(el===filter)));let shown=0;const rows=document.querySelectorAll("[data-auth-kind]");rows.forEach(el=>{el.hidden=filter.dataset.filter!=="all"&&el.dataset.authKind!==filter.dataset.filter;if(!el.hidden)shown++;});const empty=document.getElementById("filter-empty");if(empty)empty.hidden=shown>0||!rows.length;}
});

const review=document.querySelector("dialog.pair-review");
if(review){
  review.close();
  review.addEventListener("cancel",()=>location.assign("/pair/verify"));
  review.showModal();
}
document.querySelectorAll("[data-rename]").forEach(dialog=>{
  const form=dialog.querySelector("form");
  dialog.addEventListener("beforetoggle",event=>{
    if(event.newState==="open")form.reset();
  });
  dialog.querySelector("[data-restore]").addEventListener("click",()=>{
    form.elements.namedItem("name").value="";
    form.requestSubmit();
  });
  if(dialog.hasAttribute("data-reopen"))dialog.showPopover();
});
