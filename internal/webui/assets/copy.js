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
