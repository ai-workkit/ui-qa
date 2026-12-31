// 누른 자리와 연 화면을 /collect로 보낸다. 입력칸의 값과 키 입력은 읽지 않는다.
{
  const send = (type, target) => fetch('/collect', {
    method: 'POST',
    keepalive: true, // 화면을 떠나도 끝까지 보낸다
    body: JSON.stringify({ type, target, path: location.pathname, at: Math.round(performance.timeOrigin + performance.now()) }),
  }).then((res) => { if (!res.ok) console.error('클릭 수집 실패: ' + res.status); });
  send('view');
  addEventListener('pageshow', (event) => { if (event.persisted) send('view'); }); // 뒤로 가기로 되살린 화면
  document.addEventListener('click', (event) => {
    if (!event.isTrusted || event.detail === 0) return; // 키보드(Enter)가 만든 클릭
    const el = event.target.closest('a[href], button, input, textarea, select, [role=button]');
    if (!el) return send('click', { role: 'other', name: '' });
    const field = ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName);
    const role = { A: 'link', INPUT: 'textbox', TEXTAREA: 'textbox', SELECT: 'select' }[el.tagName] ?? 'button';
    const name = field ? el.labels[0]?.innerText ?? '' : el.innerText;
    send('click', { role, name: name.trim() });
  }, true);
}
