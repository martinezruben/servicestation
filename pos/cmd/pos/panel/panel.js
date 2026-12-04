// Panel de estación: habla con la API /v1 del propio POS. Sin dependencias ni paso de compilación.
// Todo texto que viene de la API entra al DOM con textContent (nunca innerHTML).
const app = document.getElementById('app');

// ---------- utilidades ----------
function h(tag, props, ...hijos) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v === false || v == null) continue;
    if (k === 'class') e.className = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k in e && k !== 'list') e[k] = v;
    else e.setAttribute(k, v === true ? '' : v);
  }
  for (const x of hijos.flat()) if (x != null && x !== false) e.append(x.nodeType ? x : document.createTextNode(String(x)));
  return e;
}
const fmtDinero = n => new Intl.NumberFormat('es-DO', { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(n ?? 0);
const fmtVol = n => new Intl.NumberFormat('es-DO', { minimumFractionDigits: 3, maximumFractionDigits: 3 }).format(n ?? 0);
const fmtFecha = s => { if (!s) return ''; const d = new Date(s); return isNaN(d) ? '' : d.toLocaleString('es-DO', { timeZone: 'America/Santo_Domingo', dateStyle: 'short', timeStyle: 'medium' }); };
const guardar = (k, v, sess) => { try { (sess ? sessionStorage : localStorage).setItem(k, v); } catch {} };
const leer = (k, sess) => { try { return (sess ? sessionStorage : localStorage).getItem(k); } catch { return null; } };
const borrar = (k, sess) => { try { (sess ? sessionStorage : localStorage).removeItem(k); } catch {} };

const S = { clave: leer('panel_clave'), token: leer('panel_token', true), sesion: null, vista: 'tablero', refresco: null };
const tiene = p => !!S.sesion && S.sesion.permisos.includes(p);

async function api(metodo, ruta, cuerpo) {
  const cab = { 'X-Terminal-Key': S.clave || '' };
  if (S.token) cab['Authorization'] = 'Bearer ' + S.token;
  if (cuerpo !== undefined) cab['Content-Type'] = 'application/json';
  let r;
  try {
    r = await fetch('/v1' + ruta, { method: metodo, headers: cab, body: cuerpo === undefined ? undefined : JSON.stringify(cuerpo) });
  } catch {
    return { ok: false, status: 0, data: { error: 'Sin conexión con el POS' } };
  }
  const tipo = r.headers.get('content-type') || '';
  let data = null;
  if (r.status !== 204) data = tipo.includes('json') ? await r.json().catch(() => null) : await r.text();
  if (r.status === 401 && S.token) { salir(false); }
  return { ok: r.ok, status: r.status, data };
}
const msgError = r => (r.data && r.data.error) || 'Error ' + r.status;

function detenerRefresco() {
  if (S.refresco) { clearInterval(S.refresco); S.refresco = null; }
  if (S.vivo) { S.vivo.cerrar(); S.vivo = null; }
}
function refrescar(fn, ms) { detenerRefresco(); fn(); S.refresco = setInterval(fn, ms); }

// Tiempo real: con WebSocket (ticket de un solo uso) cada evento dispara una lectura; si el socket cae se vuelve
// al sondeo rápido y se reintenta. Con el socket vivo basta un sondeo lento de respaldo.
function refrescarVivo(fn, msRapido, msLento) {
  detenerRefresco();
  let cerrado = false, ws = null, espera = 1000, pendiente = null, timerSondeo = null, vivo = false;
  const sondeo = ms => { clearInterval(timerSondeo); timerSondeo = setInterval(fn, ms); };
  const disparar = () => { if (pendiente) return; pendiente = setTimeout(() => { pendiente = null; fn(); }, 150); };
  async function abrir() {
    if (cerrado) return;
    const r = await api('POST', '/eventos/ticket');
    if (cerrado) return;
    if (!r.ok) { if (r.status === 401) return; return reintentar(); }
    const url = (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/v1/eventos?ticket=' + encodeURIComponent(r.data.ticket);
    try { ws = new WebSocket(url); } catch { return reintentar(); }
    ws.onopen = () => { vivo = true; espera = 1000; sondeo(msLento); fn(); S.enVivo && S.enVivo(true); };
    ws.onmessage = ev => {
      let m; try { m = JSON.parse(ev.data); } catch { return; }
      if (m.tipo === 'hola' && m.perdido) return fn();
      if (/^(venta|cara|conexion|precios)\./.test(m.tipo || '')) disparar();
    };
    ws.onclose = () => { vivo = false; sondeo(msRapido); S.enVivo && S.enVivo(false); reintentar(); };
    ws.onerror = () => { try { ws.close(); } catch {} };
  }
  function reintentar() { if (cerrado) return; setTimeout(abrir, espera); espera = Math.min(espera * 2, 15000); }
  fn(); sondeo(msRapido); abrir();
  S.vivo = { cerrar() { cerrado = true; clearInterval(timerSondeo); clearTimeout(pendiente); if (ws) { ws.onclose = null; try { ws.close(); } catch {} } }, get activo() { return vivo; } };
}

function salir(avisar) {
  detenerRefresco();
  S.token = null; S.sesion = null; borrar('panel_token', true);
  pantallaPIN(avisar === false ? 'La sesión terminó. Entra de nuevo.' : '');
}

// ---------- acceso ----------
// Identificador de este navegador: es lo que se da de alta en el BOS (con la IP de este equipo) para registrarlo.
function dispositivoWeb() {
  let d = leer('panel_dispositivo');
  if (!d) {
    const b = new Uint8Array(6); crypto.getRandomValues(b);
    d = 'web:' + Array.from(b, x => x.toString(16).padStart(2, '0')).join('');
    guardar('panel_dispositivo', d);
  }
  return d;
}

function pantallaClave(error) {
  detenerRefresco();
  const campo = h('input', { type: 'password', autocomplete: 'off', required: true, 'aria-label': 'Clave del panel' });
  const registro = h('div'); // solo en modo BOS: registrar este navegador con el código de 6 dígitos
  app.replaceChildren(h('div', { class: 'login tarjeta' },
    h('h1', null, 'Panel de estación'),
    h('p', null, 'Esta pantalla es una terminal registrada en el POS. Escribe su clave una sola vez; queda guardada en este navegador.'),
    error && h('div', { class: 'error-banda', role: 'alert' }, error),
    registro,
    h('form', { onsubmit: async e => {
        e.preventDefault();
        S.clave = campo.value.trim(); guardar('panel_clave', S.clave);
        pantallaPIN('');
      } },
      h('label', { class: 'campo' }, 'Clave de la terminal', campo),
      h('button', { class: 'btn primario', type: 'submit' }, 'Continuar'))));
  campo.focus();
  // Con BOS las terminales se crean allá y se registran con un código; sin BOS (modo autónomo) basta la clave tk_ de arriba.
  api('GET', '/estado').then(r => {
    if (!r.ok || !r.data || !r.data.modo_bos || !document.body.contains(campo)) return;
    const codigo = h('input', { type: 'text', inputMode: 'numeric', autocomplete: 'off', maxLength: 6, placeholder: '000000', 'aria-label': 'Código de registro de 6 dígitos' });
    const banda2 = h('div', { role: 'alert' });
    const registrar = async () => {
      const x = await api('POST', '/terminales/registro', { dispositivo: dispositivoWeb(), codigo: codigo.value });
      codigo.value = '';
      if (!x.ok) { banda2.className = 'error-banda'; banda2.textContent = msgError(x); return; }
      S.clave = x.data.clave; guardar('panel_clave', S.clave); // la clave la generó el POS; no se muestra
      pantallaPIN('');
    };
    codigo.addEventListener('input', () => { codigo.value = codigo.value.replace(/\D/g, ''); if (codigo.value.length === 6) registrar(); });
    registro.replaceChildren(
      h('p', { class: 'nota' }, 'Modo BOS: da de alta este navegador en el BOS con este ID y registra con el código (Accesos → Registrar esta terminal): ', h('b', { class: 'id-dispositivo' }, dispositivoWeb())),
      banda2,
      h('label', { class: 'campo' }, 'Código de registro (6 dígitos)', codigo),
      h('hr'));
  });
}

function pantallaPIN(aviso) {
  detenerRefresco();
  const campo = h('input', { type: 'password', inputMode: 'numeric', autocomplete: 'off', maxLength: 4, required: true, 'aria-label': 'PIN' });
  campo.addEventListener('input', () => { campo.value = campo.value.replace(/\D/g, ''); if (campo.value.length === 4) campo.form.requestSubmit(); });
  const banda = h('div', { role: 'alert' });
  if (aviso) { banda.className = 'aviso-banda'; banda.textContent = aviso; }
  app.replaceChildren(h('div', { class: 'login tarjeta' },
    h('h1', null, 'Entrar'),
    banda,
    h('form', { onsubmit: async e => {
        e.preventDefault();
        const r = await api('POST', '/sesion', { pin: campo.value });
        campo.value = '';
        if (!r.ok) {
          banda.className = 'error-banda';
          banda.textContent = r.status === 401 ? 'PIN o clave de terminal incorrectos.' : r.status === 429 ? 'Terminal bloqueada por intentos fallidos. Pide a un supervisor que la desbloquee.' : msgError(r);
          return;
        }
        S.token = r.data.token; guardar('panel_token', S.token, true); S.sesion = r.data;
        iniciar();
      } },
      h('label', { class: 'campo' }, 'PIN', campo),
      h('button', { class: 'btn primario', type: 'submit' }, 'Entrar'),
      h('button', { class: 'btn', type: 'button', onclick: () => { borrar('panel_clave'); S.clave = null; pantallaClave(''); } }, 'Cambiar la clave de la terminal'))));
  campo.focus();
}

function pantallaCambioPIN() {
  detenerRefresco();
  const a = h('input', { type: 'password', inputMode: 'numeric', maxLength: 4, required: true });
  const n = h('input', { type: 'password', inputMode: 'numeric', maxLength: 4, required: true });
  const banda = h('div', { role: 'alert' });
  app.replaceChildren(h('div', { class: 'login tarjeta' },
    h('h1', null, 'Cambia tu PIN'),
    h('p', null, 'Tu PIN es temporal. Elige uno nuevo de 4 dígitos (sin repetidos ni secuencias; no puede ser el de otro usuario de la estación).'),
    banda,
    h('form', { onsubmit: async e => {
        e.preventDefault();
        const r = await api('POST', '/sesion/pin', { pin_actual: a.value, pin_nuevo: n.value });
        if (!r.ok) { banda.className = 'error-banda'; banda.textContent = msgError(r); return; }
        const s = await api('GET', '/sesion');
        if (s.ok) { S.sesion = s.data; iniciar(); } else salir(false);
      } },
      h('label', { class: 'campo' }, 'PIN actual', a),
      h('label', { class: 'campo' }, 'PIN nuevo', n),
      h('button', { class: 'btn primario', type: 'submit' }, 'Cambiar PIN'))));
  a.focus();
}

async function iniciar() {
  if (!S.clave) return pantallaClave('');
  if (!S.token) return pantallaPIN('');
  if (!S.sesion) {
    const r = await api('GET', '/sesion');
    if (!r.ok) return pantallaPIN(r.status === 401 ? '' : msgError(r));
    S.sesion = r.data;
  }
  if (S.sesion.pin_temporal) return pantallaCambioPIN();
  armarMarco();
}

// ---------- marco ----------
const VISTAS = [
  { id: 'tablero', ico: '▦', titulo: 'Tablero', ver: () => true, f: vistaTablero },
  { id: 'ventas', ico: '☰', titulo: 'Ventas', ver: () => true, f: vistaVentas },
  { id: 'turnos', ico: '◔', titulo: 'Turnos', ver: () => true, f: vistaTurnos },
  { id: 'precios', ico: '$', titulo: 'Precios', ver: () => true, f: vistaPrecios },
  { id: 'reportes', ico: '▤', titulo: 'Reportes', ver: () => tiene('reportes.todos'), f: vistaReportes },
  { id: 'tanques', ico: '◍', titulo: 'Tanques', ver: () => tiene('reportes.turno'), f: vistaTanques },
  { id: 'lecturas', ico: '⛽', titulo: 'Lecturas', ver: () => tiene('reportes.turno'), f: vistaLecturas },
  { id: 'sync', ico: '⇄', titulo: 'Sync', ver: () => tiene('reportes.turno'), f: vistaSync },
  { id: 'config', ico: '⚙', titulo: 'Config', ver: () => tiene('config.editar'), f: vistaConfig },
  { id: 'accesos', ico: '⚿', titulo: 'Accesos', ver: () => tiene('usuarios.ver') || tiene('terminales.ver'), f: vistaAccesos },
];

let estadoPOS = null;
function armarMarco() {
  const chipFusion = h('span', { class: 'chip inactivo', id: 'chip-fusion' }, 'Fusion…');
  const chipBOS = h('span', { class: 'chip info', id: 'chip-bos', hidden: true }, 'Modo BOS');
  const chipVivo = h('span', { class: 'chip inactivo', id: 'chip-vivo', hidden: true }, '');
  S.enVivo = v => { chipVivo.hidden = false; chipVivo.textContent = v ? 'En vivo' : 'Sondeo'; chipVivo.className = 'chip ' + (v ? 'ok' : 'aviso'); };
  S.ocultarVivo = () => { chipVivo.hidden = true; };
  const main = h('main', { class: 'contenedor', id: 'vista' });
  const riel = h('nav', { class: 'riel glass', 'aria-label': 'Secciones' });
  const pintarTabs = () => riel.replaceChildren(...VISTAS.filter(v => v.ver()).map(v =>
    h('button', { type: 'button', 'aria-current': S.vista === v.id ? 'page' : false, onclick: () => { S.vista = v.id; pintarTabs(); abrirVista(); } },
      h('span', { class: 'ico', 'aria-hidden': 'true' }, v.ico), v.titulo)));
  pintarTabs();
  S.ir = id => { S.vista = id; pintarTabs(); abrirVista(); };
  const reloj = h('span', { class: 'reloj' }, '');
  const tic = () => { reloj.textContent = new Date().toLocaleTimeString('es-DO', { timeZone: 'America/Santo_Domingo', hour: '2-digit', minute: '2-digit', hour12: false }); };
  tic(); setInterval(tic, 15000);
  app.replaceChildren(
    h('header', { class: 'barra' }, h('div', { class: 'fila' },
      h('span', { class: 'logo', 'aria-hidden': 'true' }, '⛽'),
      h('span', { class: 'marca' }, 'Panel de estación', h('small', null, S.sesion.usuario.nombre + ' · ' + S.sesion.usuario.perfil)),
      h('span', { class: 'espacio' }), chipVivo, chipBOS, chipFusion, reloj,
      h('button', { class: 'btn', type: 'button', onclick: async () => { await api('DELETE', '/sesion'); salir(true); } }, 'Salir'))),
    h('div', { class: 'estructura' }, riel, main));
  async function sondearEstado() {
    const r = await api('GET', '/estado');
    if (!r.ok) return;
    estadoPOS = r.data;
    chipFusion.textContent = r.data.fusion_conectado ? 'Fusion conectado' : 'Fusion desconectado';
    chipFusion.className = 'chip ' + (r.data.fusion_conectado ? 'ok' : 'error');
    chipBOS.hidden = !r.data.modo_bos;
  }
  sondearEstado(); setInterval(sondearEstado, 5000);
  abrirVista();
}
function abrirVista() {
  detenerRefresco();
  if (S.ocultarVivo) S.ocultarVivo();
  const v = VISTAS.find(x => x.id === S.vista) || VISTAS[0];
  const main = document.getElementById('vista');
  main.replaceChildren();
  v.f(main);
}
const vacio = t => h('div', { class: 'vacio' }, t);
const banda = (clase, t) => h('div', { class: clase, role: 'status' }, t);

// ---------- tablero ----------
function infoCara(c, porCobrar) {
  const e = String(c.estado || '').toUpperCase();
  if (porCobrar && porCobrar.has(c.cara) && !/FUELLING|STARTED|STARTING|ERROR|INOPERATIVE|OFFLINE/.test(e)) return { t: 'Por cobrar', k: 'cobrar' };
  if (/FUELLING|STARTED|STARTING/.test(e)) return { t: 'Despachando', k: 'despachando' };
  if (/AUTHORI[SZ]ED/.test(e)) return { t: 'Autorizada', k: 'autorizada' };
  if (/CALLING|REQUESTED|CONSENT/.test(e)) return { t: 'Llamando', k: 'llamando' };
  if (/SUSPENDED|PAUSED/.test(e)) return { t: 'En pausa', k: 'pausa' };
  if (/READY|IDLE/.test(e)) return c.ocupada ? { t: 'Por cobrar', k: 'cobrar' } : { t: 'Libre', k: 'libre' };
  if (/CLOSED/.test(e)) return { t: 'Bloqueada', k: 'bloqueada' };
  if (/ERROR|INOPERATIVE|OFFLINE/.test(e)) return { t: 'Sin comunicación', k: 'sin' };
  return { t: c.estado || '—', k: 'sin' };
}
const LEYENDA = [['Libre', 'libre'], ['Llamando', 'llamando'], ['Autorizada', 'autorizada'], ['Despachando', 'despachando'], ['En pausa', 'pausa'], ['Por cobrar', 'cobrar'], ['Bloqueada', 'bloqueada'], ['Sin comunicación', 'sin']];
function vistaTablero(main) {
  const zona = h('div'); const venActivas = h('div'); const alertas = h('div', { class: 'alertas' }); const ctx = h('aside', { class: 'contexto', 'aria-label': 'Detalle de la cara' });
  const izq = h('div', { class: 'col-caras' }, h('h1', null, 'Caras'), h('div', { class: 'leyenda' }, LEYENDA.map(l => h('span', { class: l[1] }, l[0]))), zona, h('h2', null, 'Ventas en curso'), venActivas, h('h2', null, 'Alertas activas'), alertas);
  main.append(h('div', { class: 'tablero' }, izq, ctx));
  let caras = [], sel = S.caraSel || 0, hist = [], porCobrar = new Set(), ultimaFirma = '';
  const FIN = ['CERRADA', 'CANCELADA', 'FALLIDA'];
  const dato = (k, v) => h('div', { class: 'dato-ctx' }, h('div', { class: 'k' }, k), h('div', { class: 'v' }, v));
  // ---- acciones (usan la API de ventas; el turno y los permisos los valida el POS) ----
  const accion = { monto: 1000, pago: 'efectivo', libre: '', reqId: null, msg: null, trabajando: false };
  const nuevoId = () => (crypto.randomUUID ? crypto.randomUUID() : 'p-' + Date.now() + '-' + Math.random().toString(16).slice(2));
  async function ejecutar(fn) {
    if (accion.trabajando) return;
    accion.trabajando = true; accion.msg = null; pintarContexto();
    const r = await fn();
    accion.trabajando = false;
    accion.msg = r.ok ? { k: 'ok-banda', t: 'Hecho.' } : { k: 'error-banda', t: msgError(r) };
    if (r.ok) accion.reqId = null;
    await leerTablero();
  }
  const chipSel = (txt, activo, f) => h('button', { type: 'button', class: 'opcion' + (activo ? ' on' : ''), 'aria-pressed': activo ? 'true' : 'false', onclick: f }, txt);
  function accionesCara(c, activas) {
    const partes = [];
    const puedeCrear = tiene('venta.crear'), puedeCobrar = tiene('venta.cobrar');
    if (puedeCrear && c.disponible) {
      const monto = accion.libre !== '' ? Number(accion.libre) : accion.monto;
      const valido = monto > 0 && monto <= 100000;
      const campo = h('input', { type: 'number', min: 1, max: 100000, placeholder: 'Otro monto', value: accion.libre, 'aria-label': 'Otro monto en pesos',
        oninput: e => { accion.libre = e.target.value; const m = Number(accion.libre || accion.monto); const ok = m > 0 && m <= 100000; boton.disabled = !ok || accion.trabajando; boton.textContent = 'Autorizar RD$ ' + fmtDinero(ok ? m : 0) + ' · ' + accion.pago; } });
      const boton = h('button', { class: 'btn primario', type: 'button', disabled: !valido || accion.trabajando,
        onclick: () => { if (!accion.reqId) accion.reqId = nuevoId(); const m = accion.libre !== '' ? Number(accion.libre) : accion.monto;
          ejecutar(() => api('POST', '/ventas', { request_id: accion.reqId, cara: c.cara, forma_pago: accion.pago, monto: m })); } },
        'Autorizar RD$ ' + fmtDinero(valido ? monto : 0) + ' · ' + accion.pago);
      partes.push(h('div', { class: 'accion' }, h('div', { class: 'k' }, 'Preautorizar'),
        h('div', { class: 'opciones' }, [500, 1000, 2000, 5000].map(m => chipSel('RD$ ' + m.toLocaleString('es-DO'), accion.libre === '' && accion.monto === m, () => { accion.monto = m; accion.libre = ''; pintarContexto(); })), campo),
        h('div', { class: 'opciones' }, ['efectivo', 'tarjeta', 'credito', 'flota'].map(p => chipSel(p === 'credito' ? 'crédito' : p, accion.pago === p, () => { accion.pago = p; pintarContexto(); }))),
        boton));
    }
    if (puedeCobrar) for (const v of activas.filter(x => x.estado === 'COLGADA')) {
      partes.push(h('div', { class: 'accion' }, h('div', { class: 'k' }, 'Cobrar venta'),
        h('button', { class: 'btn primario', type: 'button', disabled: accion.trabajando, onclick: () => ejecutar(() => api('POST', '/ventas/' + v.id + '/cobro')) },
          'Cobrar RD$ ' + fmtDinero(v.monto) + ' · ' + (v.forma_pago || ''))));
    }
    if (puedeCrear) for (const v of activas.filter(x => ['AUTORIZADA', 'ABIERTA'].includes(x.estado))) {
      partes.push(h('div', { class: 'accion' }, h('button', { class: 'btn peligro', type: 'button', disabled: accion.trabajando,
        onclick: () => ejecutar(() => api('DELETE', '/ventas/' + v.id)) }, 'Detener venta (cancelar autorización)')));
    }
    if (accion.msg) partes.push(banda(accion.msg.k, accion.msg.t));
    partes.push(h('p', { class: 'nota' }, 'Hold, bloquear cara y reimprimir se activan cuando el Fusion confirme esos comandos y exista la impresión.'));
    return h('div', { class: 'acciones' }, partes);
  }
  function pintarContexto() {
    const c = caras.find(x => x.cara === sel);
    if (!c) { ultimaFirma = ''; ctx.replaceChildren(vacio('Elige una cara para ver su venta.')); return; }
    const i = infoCara(c, porCobrar);
    const act = hist.find(v => !FIN.includes(v.estado));
    const resto = hist.filter(v => v !== act).slice(0, 5);
    // no repintar si nada cambió: así no se pierde el foco ni lo que el usuario escribe en "Otro monto"
    const firma = JSON.stringify([c, act, resto, hist.map(v => v.id + v.estado), accion.monto, accion.pago, accion.trabajando, accion.msg, porCobrar.has(c.cara)]);
    if (firma === ultimaFirma) return;
    ultimaFirma = firma;
    ctx.replaceChildren(
      h('div', { class: 'ctx-cab' }, h('div', { class: 'ctx-titulo' }, 'Cara ' + String(c.cara).padStart(2, '0')), h('span', { class: 'est ' + i.k }, i.t),
        h('button', { class: 'btn', type: 'button', 'aria-label': 'Cerrar detalle', onclick: () => { sel = S.caraSel = 0; pintarCaras(); pintarContexto(); } }, '✕')),
      act ? h('div', { class: 'venta-act ' + i.k },
        h('div', { class: 'k' }, 'Venta actual · ' + act.estado),
        h('div', { class: 'monto' }, 'RD$ ' + fmtDinero(act.monto)),
        h('div', { class: 'vol' }, fmtVol(act.volumen) + ' gal · RD$ ' + fmtDinero(act.precio) + ' / gal'),
        h('div', { class: 'ctx-datos' }, dato('Pago', act.forma_pago || '—'), dato('Lectura inicial', fmtVol(act.lectura_inicial)), dato('Lectura actual', act.lectura_final ? fmtVol(act.lectura_final) : '—')),
        act.anomalia && banda('aviso-banda', act.anomalia))
        : h('div', { class: 'venta-act libre' }, h('div', { class: 'k' }, 'Sin venta en curso')),
      accionesCara(c, hist.filter(v => !FIN.includes(v.estado))),
      h('h2', null, 'Últimas ventas · Cara ' + String(c.cara).padStart(2, '0')),
      resto.length ? h('ul', { class: 'hist' }, resto.map(v => h('li', null,
        h('span', { class: 'chip ' + (v.estado === 'CERRADA' ? 'ok' : v.estado === 'FALLIDA' ? 'error' : 'inactivo') }, v.estado),
        h('span', null, fmtVol(v.volumen) + ' gal'), h('b', { class: 'num' }, 'RD$ ' + fmtDinero(v.monto)), h('span', { class: 'sub' }, v.forma_pago || '—'),
        h('span', { class: 'sub num' }, v.estado === 'CERRADA' ? fmtVol(v.lectura_inicial) + ' → ' + fmtVol(v.lectura_final) : '')))) : vacio('Sin ventas anteriores.'));
  }
  function pintarCaras() {
    zona.replaceChildren(h('div', { class: 'caras' }, caras.map(x => {
      const i = infoCara(x, porCobrar);
      return h('button', { type: 'button', class: 'cara ' + i.k + (x.cara === sel ? ' elegida' : ''), 'aria-pressed': x.cara === sel ? 'true' : 'false', 'aria-label': 'Cara ' + x.cara + ', ' + i.t,
        onclick: () => { sel = S.caraSel = x.cara; hist = []; accion.msg = null; accion.libre = ''; accion.reqId = null; pintarCaras(); pintarContexto(); } },
        h('div', { class: 'cabeza' }, h('div', { class: 'num' }, String(x.cara).padStart(2, '0')), h('div', { class: 'est' }, i.t)),
        h('div', { class: 'grande' }, i.k === 'cobrar' ? 'Cobrar' : x.ocupada ? 'Venta activa' : 'Lista'));
    })));
  }
  async function pintarAlertas(fusionOK, ventas) {
    const lista = [];
    if (!fusionOK) lista.push({ k: 'error', t: 'Fusion sin conexión', d: 'no se pueden leer ni autorizar surtidores', a: 'config' });
    for (const c of caras) { const i = infoCara(c, porCobrar); if (i.k === 'sin') lista.push({ k: 'inactivo', t: 'Cara ' + String(c.cara).padStart(2, '0'), d: 'sin comunicación', cara: c.cara }); }
    const cobrar = [...porCobrar].sort((a, b) => a - b);
    if (cobrar.length) lista.push({ k: 'cobrar', t: cobrar.length + ' cara(s) por cobrar', d: 'caras ' + cobrar.join(', '), cara: cobrar[0] });
    const anom = ventas.filter(v => v.anomalia);
    if (anom.length) lista.push({ k: 'aviso', t: 'Venta con anomalía', d: 'cara ' + anom[0].cara + ': ' + anom[0].anomalia, a: 'ventas' });
    const [hu, sy, tq] = await Promise.all([tiene('huerfanas.resolver') ? api('GET', '/huerfanas?estado=pendiente') : null, tiene('reportes.turno') ? api('GET', '/sync') : null, tiene('reportes.turno') ? api('GET', '/tanques') : null]);
    if (tq && tq.ok && tq.data.configurado) {
      if (!tq.data.conectado) lista.push({ k: 'aviso', t: 'TG sin datos', d: 'no se leen los tanques', a: 'tanques' });
      for (const t of tq.data.tanques) for (const a of t.alertas || []) lista.push({ k: 'aviso', t: (a === 'BAJO' ? 'Tanque bajo' : 'Agua en tanque') + ' ' + t.numero, d: t.nivel_pct + ' % · agua ' + t.agua, a: 'tanques' });
    }
    const nh = hu && hu.ok ? (hu.data.huerfanas || []).length : 0;
    if (nh) lista.push({ k: 'aviso', t: nh + ' transacción(es) huérfana(s)', d: 'hay que resolverlas antes de cerrar turno', a: 'turnos' });
    if (sy && sy.ok && sy.data.activo && sy.data.fallos > 0) lista.push({ k: 'aviso', t: 'Host maestro sin respuesta', d: sy.data.fallos + ' intentos seguidos fallidos', a: 'sync' });
    alertas.replaceChildren(...(lista.length ? lista.map(a => h('button', { type: 'button', class: 'alerta ' + a.k, onclick: () => { if (a.cara) { sel = S.caraSel = a.cara; hist = []; pintarCaras(); pintarContexto(); } else S.ir(a.a); } },
      h('b', null, a.t), ' · ' + a.d, h('span', { class: 'ver' }, 'Ver ›'))) : [vacio('Sin alertas.')]));
  }
  const leerTablero = async () => {
    const pedidos = [api('GET', '/caras'), api('GET', '/ventas?limite=100')];
    if (sel) pedidos.push(api('GET', '/ventas?limite=6&cara=' + sel));
    const [c, v, hh] = await Promise.all(pedidos);
    if (v.ok) porCobrar = new Set(v.data.ventas.filter(x => x.estado === 'COLGADA' || x.estado === 'COBRANDO').map(x => x.cara));
    if (!c.ok) {
      caras = [];
      zona.replaceChildren(c.status === 503 ? banda('aviso-banda', 'El POS no tiene conexión con el Fusion: no se pueden leer los surtidores.') : banda('error-banda', msgError(c)));
    } else if (!c.data.caras.length) {
      caras = []; zona.replaceChildren(vacio('El Fusion no reporta caras.'));
    } else { caras = c.data.caras; pintarCaras(); }
    if (hh && hh.ok) hist = hh.data.ventas;
    pintarContexto();
    pintarAlertas(c.ok, v.ok ? v.data.ventas : []);
    if (v.ok) {
      const enCurso = v.data.ventas.filter(x => !FIN.includes(x.estado));
      venActivas.replaceChildren(enCurso.length ? tablaVentas(enCurso) : vacio('No hay ventas en curso.'));
    }
  };
  refrescarVivo(leerTablero, 2000, 10000);
}

// ---------- ventas ----------
const ESTADOS_VENTA = ['CREADA', 'AUTORIZANDO', 'AUTORIZADA', 'ABIERTA', 'DESPACHANDO', 'COLGADA', 'COBRANDO', 'CERRADA', 'CANCELADA', 'FALLIDA'];
function tablaVentas(vs) {
  const chip = e => h('span', { class: 'chip ' + (e === 'CERRADA' ? 'ok' : e === 'FALLIDA' ? 'error' : e === 'CANCELADA' ? 'inactivo' : 'info') }, e);
  return h('div', { class: 'tabla-caja' }, h('table', null,
    h('thead', null, h('tr', null, h('th', null, 'Cara'), h('th', null, 'Estado'), h('th', null, 'Pago'), h('th', { class: 'num' }, 'Volumen'), h('th', { class: 'num' }, 'Precio'), h('th', { class: 'num' }, 'Monto'), h('th', null, 'Anomalía'))),
    h('tbody', null, vs.map(v => h('tr', null, h('td', null, v.cara), h('td', null, chip(v.estado)), h('td', null, v.forma_pago || '—'),
      h('td', { class: 'num' }, fmtVol(v.volumen)), h('td', { class: 'num' }, fmtDinero(v.precio)), h('td', { class: 'num' }, fmtDinero(v.monto)), h('td', null, v.anomalia || ''))))));
}
function vistaVentas(main) {
  const est = h('select', null, h('option', { value: '' }, 'Todos'), ESTADOS_VENTA.map(e => h('option', { value: e }, e)));
  const cara = h('input', { type: 'number', min: 1, max: 99, placeholder: 'Todas', class: 'ancho90' });
  const lim = h('select', null, [25, 50, 100].map(n => h('option', { value: n }, n)));
  const zona = h('div');
  const cargar = async () => {
    const q = new URLSearchParams({ limite: lim.value });
    if (est.value) q.set('estado', est.value);
    if (cara.value) q.set('cara', cara.value);
    const r = await api('GET', '/ventas?' + q);
    zona.replaceChildren(!r.ok ? banda('error-banda', msgError(r)) : r.data.ventas.length ? tablaVentas(r.data.ventas) : vacio('Sin ventas con ese filtro.'));
  };
  main.append(h('h1', null, 'Ventas'),
    h('div', { class: 'filtros' }, h('label', { class: 'campo' }, 'Estado', est), h('label', { class: 'campo' }, 'Cara', cara), h('label', { class: 'campo' }, 'Cantidad', lim),
      h('button', { class: 'btn', type: 'button', onclick: cargar }, 'Actualizar')),
    zona);
  [est, cara, lim].forEach(x => x.addEventListener('change', cargar));
  refrescar(cargar, 5000);
}

// ---------- turnos ----------
function datos(pares) {
  return h('div', { class: 'rejilla' }, pares.map(([k, v]) => h('div', { class: 'tarjeta dato' }, h('div', { class: 'v' }, v), h('div', { class: 'k' }, k))));
}
function vistaTurnos(main) {
  const actual = h('div'); const reporte = h('div'); const cuadre = h('div'); const lista = h('div'); const huerf = h('div');
  main.append(h('h1', null, 'Mi turno'), actual, reporte, cuadre);
  if (tiene('reportes.turno')) main.append(h('h2', null, 'Turnos recientes'), lista);
  if (tiene('huerfanas.resolver')) main.append(h('h2', null, 'Transacciones huérfanas pendientes'), huerf);

  async function verReporte(id) {
    const r = await api('GET', '/turnos/' + encodeURIComponent(id) + '/reporte');
    reporte.replaceChildren(r.ok ? h('div', null, h('h2', null, 'Reporte del turno (58 mm)'), h('pre', { class: 'reporte' }, r.data)) : banda('error-banda', msgError(r)));
  }
  async function verCuadre(id) {
    const r = await api('GET', '/turnos/' + encodeURIComponent(id) + '/cuadre');
    if (!r.ok) { cuadre.replaceChildren(banda('error-banda', msgError(r))); return; }
    const pc = r.data.por_combustible || []; const tot = (r.data.turno && r.data.turno.totalizadores) || [];
    const sumV = pc.reduce((a, x) => a + x.volumen, 0); const sumM = pc.reduce((a, x) => a + x.monto, 0);
    cuadre.replaceChildren(h('h2', null, 'Cuadre por combustible'),
      !pc.length ? vacio('Sin ventas cerradas en este turno.') : h('div', { class: 'tabla-caja' }, h('table', null,
        h('thead', null, h('tr', null, h('th', null, 'Combustible'), h('th', { class: 'num' }, 'Ventas'), h('th', { class: 'num' }, 'Volumen'), h('th', { class: 'num' }, 'Monto'))),
        h('tbody', null, pc.map(x => h('tr', null, h('td', null, x.nombre), h('td', { class: 'num' }, x.ventas), h('td', { class: 'num' }, fmtVol(x.volumen)), h('td', { class: 'num' }, fmtDinero(x.monto)))),
          h('tr', { class: 'total' }, h('td', null, 'Total'), h('td', { class: 'num' }, pc.reduce((a, x) => a + x.ventas, 0)), h('td', { class: 'num' }, fmtVol(sumV)), h('td', { class: 'num' }, fmtDinero(sumM)))))),
      h('h2', null, 'Cuadre por cara (ventas vs totalizador)'),
      !tot.length ? vacio('Sin caras con totalizador.') : h('div', { class: 'tabla-caja' }, h('table', null,
        h('thead', null, h('tr', null, h('th', null, 'Cara'), h('th', { class: 'num' }, 'Vendido (vol.)'), h('th', { class: 'num' }, 'Vendido (monto)'), h('th', { class: 'num' }, 'Dif. volumen'), h('th', { class: 'num' }, 'Dif. monto'), h('th', null, 'Estado'))),
        h('tbody', null, tot.map(c => h('tr', null, h('td', null, c.cara), h('td', { class: 'num' }, fmtVol(c.vendido_volumen)), h('td', { class: 'num' }, fmtDinero(c.vendido_monto)),
          h('td', { class: 'num' }, c.diferencia_volumen == null ? '—' : fmtVol(c.diferencia_volumen)), h('td', { class: 'num' }, c.diferencia_monto == null ? '—' : fmtDinero(c.diferencia_monto)),
          h('td', null, h('span', { class: 'chip ' + (c.estado === 'OK' ? 'ok' : c.estado === 'DIFERENCIA' ? 'error' : 'info') }, c.estado))))))),
      h('p', { class: 'nota' }, 'Los totalizadores se guardan por cara, no por manguera: la diferencia no se desglosa por combustible.'));
  }
  async function cargarActual() {
    const r = await api('GET', '/turnos/actual');
    if (r.status === 404) { actual.replaceChildren(vacio('No tienes un turno abierto. El turno se abre desde la terminal de pista.')); return; }
    if (!r.ok) { actual.replaceChildren(banda('error-banda', msgError(r))); return; }
    const t = r.data;
    actual.replaceChildren(datos([['Caras', (t.caras || []).join(', ') || '—'], ['Ventas cerradas', t.ventas], ['Total', fmtDinero(t.total)], ['Efectivo esperado', fmtDinero(t.efectivo_esperado)]]),
      h('p', null, h('button', { class: 'btn', type: 'button', onclick: () => verReporte('actual') }, 'Ver reporte'), ' ', h('button', { class: 'btn', type: 'button', onclick: () => verCuadre('actual') }, 'Cuadre')));
  }
  async function cargarLista() {
    const r = await api('GET', '/turnos?limite=20');
    if (!r.ok) { lista.replaceChildren(banda('error-banda', msgError(r))); return; }
    const ts = r.data.turnos || [];
    lista.replaceChildren(!ts.length ? vacio('Sin turnos.') : h('div', { class: 'tabla-caja' }, h('table', null,
      h('thead', null, h('tr', null, h('th', null, 'Abierto'), h('th', null, 'Estado'), h('th', null, 'Caras'), h('th', { class: 'num' }, 'Ventas'), h('th', { class: 'num' }, 'Total'), h('th', { class: 'num' }, 'Diferencia'), h('th', null, ''))),
      h('tbody', null, ts.map(t => h('tr', null, h('td', null, fmtFecha(t.abierto)), h('td', null, h('span', { class: 'chip ' + (t.estado === 'ABIERTO' ? 'info' : 'ok') }, t.estado)),
        h('td', null, (t.caras || []).join(', ')), h('td', { class: 'num' }, t.ventas), h('td', { class: 'num' }, fmtDinero(t.total)),
        h('td', { class: 'num' }, t.diferencia == null ? '—' : fmtDinero(t.diferencia)),
        h('td', null, h('button', { class: 'btn', type: 'button', onclick: () => verReporte(t.id) }, 'Reporte'), ' ', h('button', { class: 'btn', type: 'button', onclick: () => verCuadre(t.id) }, 'Cuadre'))))))));
  }
  async function cargarHuerfanas() {
    const r = await api('GET', '/huerfanas?estado=pendiente');
    if (!r.ok) { huerf.replaceChildren(banda('error-banda', msgError(r))); return; }
    const hs = r.data.huerfanas || [];
    if (!hs.length) { huerf.replaceChildren(vacio('No hay huérfanas pendientes.')); return; }
    huerf.replaceChildren(banda('aviso-banda', 'Una huérfana abierta bloquea el cierre del turno de su cara. Resolver no limpia la transacción en el Fusion.'),
      h('div', { class: 'tabla-caja' }, h('table', null,
        h('thead', null, h('tr', null, h('th', null, 'Fecha'), h('th', null, 'Cara'), h('th', { class: 'num' }, 'Volumen'), h('th', { class: 'num' }, 'Monto'), h('th', null, 'Motivo'), h('th', null, 'Nota'), h('th', null, ''))),
        h('tbody', null, hs.map(x => {
          const mot = h('select', { 'aria-label': 'Motivo' }, [['calibracion', 'Calibración'], ['cobrado_aparte', 'Cobrado aparte'], ['error_operativo', 'Error operativo'], ['otro', 'Otro']].map(([v, t]) => h('option', { value: v }, t)));
          const nota = h('input', { placeholder: 'Nota (mín. 3 letras)', 'aria-label': 'Nota' });
          return h('tr', null, h('td', null, fmtFecha(x.ts)), h('td', null, x.cara), h('td', { class: 'num' }, fmtVol(x.volumen)), h('td', { class: 'num' }, fmtDinero(x.monto)), h('td', null, mot), h('td', null, nota),
            h('td', null, h('button', { class: 'btn primario', type: 'button', onclick: async () => {
              const rr = await api('POST', '/huerfanas/' + x.id + '/resolucion', { motivo: mot.value, nota: nota.value });
              if (!rr.ok) { alert(msgError(rr)); return; }
              cargarHuerfanas();
            } }, 'Resolver')));
        })))));
  }
  refrescar(() => { cargarActual(); if (tiene('reportes.turno')) cargarLista(); if (tiene('huerfanas.resolver')) cargarHuerfanas(); }, 10000);
}

// ---------- precios ----------
function vistaPrecios(main) {
  const zona = h('div'); const aviso = h('div');
  main.append(h('h1', null, 'Precios'), aviso, zona);
  let editando = false;
  async function cargar() {
    if (editando) return;
    const r = await api('GET', '/precios');
    if (!r.ok) { zona.replaceChildren(banda('error-banda', msgError(r))); return; }
    const ps = r.data.precios || [];
    zona.replaceChildren(!ps.length ? vacio('Sin precios: el POS aún no los leyó del Fusion (los lee al conectar y cada minuto; revisa el chip Fusion y el registro del POS).') : h('div', { class: 'tabla-caja' }, h('table', null,
      h('thead', null, h('tr', null, h('th', null, 'Producto'), h('th', null, 'Nombre'), h('th', { class: 'num' }, 'Precio'), h('th', null, 'Actualizado'), tiene('precios.cambiar') && h('th', null, 'Cambiar'))),
      h('tbody', null, ps.map(p => {
        const inp = h('input', { type: 'number', step: '0.01', min: '0', class: 'ancho110', 'aria-label': 'Precio nuevo de ' + p.nombre });
        inp.addEventListener('focus', () => { editando = true; }); inp.addEventListener('blur', () => { editando = false; });
        return h('tr', null, h('td', null, p.producto), h('td', null, p.nombre, tiene('precios.cambiar') && [' ', h('button', { class: 'btn', type: 'button', 'aria-label': 'Poner nombre al producto ' + p.producto, onclick: async () => {
            const n = prompt('Nombre del producto ' + p.producto + ' (así lo ven los operarios):', p.nombre);
            if (n == null || n.trim() === '' || n.trim() === p.nombre) return;
            const rr = await api('PATCH', '/precios/' + p.producto, { nombre: n.trim() });
            if (!rr.ok) { aviso.replaceChildren(banda('error-banda', msgError(rr))); return; }
            aviso.replaceChildren(); cargar();
          } }, '✎')]), h('td', { class: 'num' }, fmtDinero(p.precio)), h('td', null, fmtFecha(p.actualizado)),
          tiene('precios.cambiar') && h('td', null, inp, ' ', h('button', { class: 'btn primario', type: 'button', onclick: async () => {
            const v = parseFloat(inp.value);
            if (!(v > 0)) { alert('Escribe un precio mayor que cero.'); return; }
            if (!confirm('Cambiar ' + p.nombre + ' de ' + fmtDinero(p.precio) + ' a ' + fmtDinero(v) + '?')) return;
            const rr = await api('PUT', '/precios/' + p.producto, { nombre: p.nombre, precio: v });
            aviso.replaceChildren(rr.ok ? banda('ok-banda', 'Orden enviada al Fusion. El precio de lista cambia cuando el Fusion la confirma (puede tardar unos segundos).') : banda('error-banda', msgError(rr)));
            editando = false; cargar();
          } }, 'Aplicar')));
      })))));
  }
  refrescar(cargar, 5000);
}

// ---------- accesos ----------
function vistaAccesos(main) {
  const us = h('div'); const te = h('div'); const nota = h('div'); const reg = h('div');
  main.append(h('h1', null, 'Accesos'), nota, reg);
  if (tiene('usuarios.ver')) main.append(h('h2', null, 'Usuarios'), us);
  if (tiene('terminales.ver')) main.append(h('h2', null, 'Terminales'), te);
  // código de registro vigente: vive fuera de la tabla para que el refresco no lo borre
  let codigoVigente = null;
  function pintarCodigo() {
    if (!codigoVigente) { reg.replaceChildren(); return; }
    const c = codigoVigente;
    reg.replaceChildren(h('div', { class: 'tarjeta codigo-registro', role: 'status' },
      h('p', null, 'Escribe este código en la terminal «', c.nombre, '» (un solo uso, vence a las ', new Date(c.vence).toLocaleTimeString('es-DO', { timeZone: 'America/Santo_Domingo' }), '):'),
      h('div', { class: 'codigo-grande' }, c.codigo),
      h('button', { class: 'btn', type: 'button', onclick: () => { codigoVigente = null; pintarCodigo(); } }, 'Cerrar')));
  }
  async function cargar() {
    if (estadoPOS && estadoPOS.modo_bos) nota.replaceChildren(banda('aviso-banda', 'Modo BOS: usuarios, perfiles, PIN y terminales se administran en el BOS. Aquí solo se consultan; el desbloqueo por intentos fallidos sigue siendo local.'));
    if (tiene('usuarios.ver')) {
      const r = await api('GET', '/usuarios');
      us.replaceChildren(!r.ok ? banda('error-banda', msgError(r)) : h('div', { class: 'tabla-caja' }, h('table', null,
        h('thead', null, h('tr', null, h('th', null, 'Nombre'), h('th', null, 'Perfil'), h('th', null, 'Estado'))),
        h('tbody', null, (r.data || []).map(u => h('tr', null, h('td', null, u.nombre), h('td', null, u.perfil),
          h('td', null, h('span', { class: 'chip ' + (u.activo ? 'ok' : 'inactivo') }, u.activo ? 'Activo' : 'Inactivo'), u.pin_temporal && ' ', u.pin_temporal && h('span', { class: 'chip aviso' }, 'PIN temporal'))))))));
    }
    if (tiene('terminales.ver')) {
      const r = await api('GET', '/terminales');
      te.replaceChildren(!r.ok ? banda('error-banda', msgError(r)) : h('div', { class: 'tabla-caja' }, h('table', null,
        h('thead', null, h('tr', null, h('th', null, 'Nombre'), h('th', null, 'Tipo'), h('th', null, 'IP'), h('th', null, 'Dispositivo'), h('th', null, 'Estado'), h('th', { class: 'num' }, 'Fallos'), h('th', null, ''))),
        h('tbody', null, (r.data || []).map(t => {
          const bloq = t.bloqueada_hasta && new Date(t.bloqueada_hasta) > new Date();
          return h('tr', null, h('td', null, t.nombre), h('td', null, t.tipo), h('td', null, t.ip || '—'), h('td', null, t.dispositivo || '—'),
            h('td', null, h('span', { class: 'chip ' + (!t.activa ? 'inactivo' : bloq ? 'error' : !t.registrada ? 'aviso' : 'ok') }, !t.activa ? 'Inactiva' : bloq ? 'Bloqueada' : !t.registrada ? 'Pendiente de registro' : 'Activa'),
              t.codigo_activo && ' ', t.codigo_activo && h('span', { class: 'chip info' }, 'Código vigente')),
            h('td', { class: 'num' }, t.fallos),
            h('td', null, tiene('terminales.administrar') && t.activa && t.dispositivo && h('button', { class: 'btn', type: 'button', onclick: async () => {
              const rr = await api('POST', '/terminales/' + t.id + '/codigo');
              if (!rr.ok) { alert(msgError(rr)); return; }
              codigoVigente = { nombre: t.nombre, codigo: rr.data.codigo, vence: rr.data.vence }; pintarCodigo(); cargar();
            } }, t.registrada ? 'Registrar de nuevo' : 'Registrar esta terminal'), ' ',
              tiene('terminales.desbloquear') && (bloq || t.fallos > 0) && h('button', { class: 'btn', type: 'button', onclick: async () => {
              const rr = await api('POST', '/terminales/' + t.id + '/desbloqueo');
              if (!rr.ok) alert(msgError(rr)); else cargar();
            } }, 'Desbloquear')));
        })))));
    }
  }
  refrescar(cargar, 10000);
}

iniciar();

// ---------- tanques (TG) ----------
function vistaTanques(main) {
  const sub = h('p', { class: 'nota' }); const zona = h('div');
  main.append(h('h1', null, 'Tanques'), sub, zona);
  async function cargar() {
    const r = await api('GET', '/tanques');
    if (!r.ok) { sub.textContent = ''; zona.replaceChildren(banda('error-banda', msgError(r))); return; }
    const d = r.data;
    if (!d.configurado) { sub.textContent = ''; zona.replaceChildren(vacio('El POS no tiene una TG configurada (arranque con -tg host:puerto).')); return; }
    sub.textContent = d.conectado ? 'Actualizado ' + hace(d.actualizado) + '. Lectura sin verificar contra una TG real; unidades las de la consola.' : '';
    if (!d.conectado) {
      zona.replaceChildren(banda('aviso-banda', 'Sin datos de la TG' + (d.actualizado ? ' (última lectura ' + hace(d.actualizado) + ')' : '') + (d.error ? ': ' + d.error : '') + '. Las ventas no se afectan.'));
      return;
    }
    zona.replaceChildren(h('div', { class: 'rejilla' }, d.tanques.map(t => h('div', { class: 'tarjeta tanque' },
      h('div', { class: 'v' }, 'Tanque ' + t.numero + ' · producto ' + t.producto),
      h('progress', { class: 'nivel ' + (t.alertas && t.alertas.includes('BAJO') ? 'bajo' : 'ok'), max: '100', value: String(t.nivel_pct), 'aria-label': 'Nivel del tanque ' + t.numero }),
      h('div', { class: 'k' }, t.nivel_pct + ' % · ' + fmtVol(t.volumen) + ' (vacío ' + fmtVol(t.vacio) + ')'),
      h('div', { class: 'k' }, 'Agua ' + t.agua + ' · temp. ' + t.temperatura + ' · altura ' + t.altura),
      (t.alertas || []).map(a => h('span', { class: 'chip error' }, a === 'BAJO' ? 'Nivel bajo' : 'Agua alta'))))));
  }
  refrescar(cargar, 15000);
}

// ---------- lecturas de totalizadores ----------
function vistaLecturas(main) {
  const zona = h('div'); const sub = h('div', { class: 'sub' });
  main.append(h('h1', null, 'Lecturas de totalizadores'), sub, zona);
  async function leer() {
    const r = await api('GET', '/totales');
    if (!r.ok) { sub.textContent = ''; zona.replaceChildren(r.status === 503 ? banda('aviso-banda', 'El POS no tiene conexión con el Fusion: no se pueden leer los totalizadores.') : banda('error-banda', msgError(r))); return; }
    sub.textContent = 'Leído del Fusion a las ' + fmtFecha(r.data.leido) + ' · volumen en galones, monto en pesos';
    const porCara = new Map();
    for (const t of r.data.totales) { if (!porCara.has(t.cara)) porCara.set(t.cara, []); porCara.get(t.cara).push(t); }
    const caras = [...porCara.keys()].sort((a, b) => a - b);
    const mangueras = [...new Set(r.data.totales.map(t => t.manguera))].sort((a, b) => a - b);
    zona.replaceChildren(!caras.length ? vacio('El Fusion no devolvió totalizadores.') : h('div', { class: 'tabla-caja' }, h('table', null,
      h('thead', null, h('tr', null, h('th', null, 'Cara'), mangueras.map(m => h('th', { class: 'num' }, 'M' + m + ' volumen')), mangueras.map(m => h('th', { class: 'num' }, 'M' + m + ' monto')))),
      h('tbody', null, caras.map(c => {
        const por = new Map(porCara.get(c).map(t => [t.manguera, t]));
        return h('tr', null, h('td', null, String(c).padStart(2, '0')),
          mangueras.map(m => h('td', { class: 'num' }, por.has(m) ? fmtVol(por.get(m).volumen) : '—')),
          mangueras.map(m => h('td', { class: 'num' }, por.has(m) ? fmtDinero(por.get(m).monto) : '—')));
      })))));
  }
  main.append(h('p', null, h('button', { class: 'btn', type: 'button', onclick: leer }, 'Leer ahora')));
  leer();
}

// ---------- sincronización y conexiones ----------
function hace(s) {
  if (!s) return 'nunca';
  const seg = Math.max(0, Math.round((Date.now() - new Date(s).getTime()) / 1000));
  return seg < 90 ? 'hace ' + seg + ' s' : seg < 5400 ? 'hace ' + Math.round(seg / 60) + ' min' : fmtFecha(s);
}
function vistaSync(main) {
  const zona = h('div');
  main.append(h('h1', null, 'Sincronización y conexiones'), zona);
  refrescar(async () => {
    const [sy, es] = await Promise.all([api('GET', '/sync'), api('GET', '/estado')]);
    if (!sy.ok) { zona.replaceChildren(banda('error-banda', msgError(sy))); return; }
    const d = sy.data;
    const filas = [
      ['Fusion (FCC)', es.ok && es.data.fusion_conectado ? 'Conectado' : 'Sin conexión', es.ok && es.data.fusion_conectado ? 'ok' : 'error'],
      ['Host maestro', !d.activo ? 'No configurado (POS autónomo)' : d.fallos > 0 ? 'Con fallos (' + d.fallos + ' seguidos)' : d.ultimo_ok ? 'Sincronizado ' + hace(d.ultimo_ok) : 'Conectando…',
        !d.activo ? 'inactivo' : d.fallos > 0 ? 'error' : d.ultimo_ok ? 'ok' : 'aviso'],
    ];
    zona.replaceChildren(
      h('div', { class: 'tabla-caja' }, h('table', null, h('tbody', null, filas.map(f => h('tr', null, h('td', null, f[0]), h('td', null, h('span', { class: 'chip ' + f[2] }, f[1]))))))),
      d.activo ? [
        h('h2', null, 'Host ' + d.host),
        datos([['Turnos por confirmar', String(d.turnos_pendientes)], ['Precios por confirmar', String(d.reportes_pendientes)], ['Último intento', hace(d.ultimo_intento)], ['Cada', d.intervalo_seg + ' s']]),
        d.ultimo_error && banda('aviso-banda', 'Último error: ' + d.ultimo_error),
      ] : vacio('Sin -host-url el POS trabaja solo; todo queda guardado en esta estación.'));
  }, 5000);
}

// ---------- configuración del FCC ----------
function vistaConfig(main) {
  const zona = h('div');
  main.append(h('h1', null, 'Configuración del FCC'), h('div', { class: 'sub' }, 'Solo lectura: el Fusion es la fuente de verdad.'), zona);
  async function cargar() {
    const r = await api('GET', '/configuracion');
    if (!r.ok) { zona.replaceChildren(banda('error-banda', msgError(r))); return; }
    const d = r.data;
    const mp = Object.entries(d.mangueras_por_cara || {}).map(([n, c]) => c + ' cara(s) con ' + n + ' manguera(s)').join(' · ') || '—';
    zona.replaceChildren(
      datos([['Fusion', d.fusion_conectado ? 'Conectado' : 'Sin conexión'], ['Modo', d.modo_bos ? 'BOS (usuarios y PIN del host)' : 'Autónomo'], ['Caras', d.caras ?? '—'], ['Mangueras', d.mangueras ?? '—']]),
      h('p', { class: 'sub' }, mp),
      h('h2', null, 'Productos y precios'),
      (d.productos || []).length ? h('div', { class: 'tabla-caja' }, h('table', null, h('thead', null, h('tr', null, h('th', null, 'Producto'), h('th', null, 'Nombre'), h('th', { class: 'num' }, 'Precio'))),
        h('tbody', null, d.productos.map(p => h('tr', null, h('td', null, p.producto), h('td', null, p.nombre), h('td', { class: 'num' }, fmtDinero(p.precio))))))) : vacio('Sin productos: el POS aún no leyó los precios del Fusion.'));
  }
  main.append(h('p', null, h('button', { class: 'btn', type: 'button', onclick: cargar }, 'Releer')));
  cargar();
}

// ---------- reportes de ventas ----------
const AGRUPAR = [['combustible', 'Combustible'], ['cara', 'Cara'], ['pago', 'Método de pago'], ['operador', 'Operador'], ['turno', 'Turno'], ['dia', 'Día']];
const hoyLocal = () => new Date().toLocaleDateString('en-CA', { timeZone: 'America/Santo_Domingo' }); // YYYY-MM-DD
function vistaReportes(main) {
  const desde = h('input', { type: 'date', value: hoyLocal() }); const hasta = h('input', { type: 'date', value: hoyLocal() });
  const agrupar = h('select', null, AGRUPAR.map(([v, t]) => h('option', { value: v }, t)));
  const zona = h('div', { class: 'imprimible' }); const aviso = h('div');
  const consulta = fmt => '/reportes/ventas?' + new URLSearchParams({ desde: desde.value, hasta: hasta.value, agrupar: agrupar.value, ...(fmt ? { formato: fmt } : {}) });
  async function generar() {
    aviso.replaceChildren();
    const r = await api('GET', consulta());
    if (!r.ok) { zona.replaceChildren(banda('error-banda', msgError(r))); return; }
    const d = r.data;
    zona.replaceChildren(
      h('h2', null, 'Ventas por ' + AGRUPAR.find(a => a[0] === d.agrupar)[1].toLowerCase() + ' · ' + (d.desde === d.hasta ? d.desde : d.desde + ' a ' + d.hasta)),
      d.filas.length ? h('div', { class: 'tabla-caja' }, h('table', null,
        h('thead', null, h('tr', null, h('th', null, AGRUPAR.find(a => a[0] === d.agrupar)[1]), h('th', { class: 'num' }, 'Ventas'), h('th', { class: 'num' }, 'Galones'), h('th', { class: 'num' }, 'Monto RD$'))),
        h('tbody', null, [...d.filas, d.total].map((f, i, a) => h('tr', { class: i === a.length - 1 ? 'total' : '' },
          h('td', null, f.nombre), h('td', { class: 'num' }, String(f.ventas)), h('td', { class: 'num' }, fmtVol(f.volumen)), h('td', { class: 'num' }, fmtDinero(f.monto))))))) : vacio('Sin ventas cobradas en ese período.'),
      h('p', { class: 'nota' }, 'Solo cuenta ventas cobradas (CERRADA). Fechas en hora de la estación.'));
  }
  async function descargar() {
    const r = await fetch('/v1' + consulta('csv'), { headers: { 'X-Terminal-Key': S.clave, Authorization: 'Bearer ' + S.token } });
    if (!r.ok) { aviso.replaceChildren(banda('error-banda', 'No se pudo descargar (' + r.status + ')')); return; }
    const url = URL.createObjectURL(await r.blob());
    const a = h('a', { href: url, download: 'ventas-' + agrupar.value + '-' + desde.value + '-a-' + hasta.value + '.csv' });
    document.body.append(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(url), 5000);
  }
  main.append(h('h1', null, 'Reportes de ventas'),
    h('div', { class: 'filtros' },
      h('label', { class: 'campo' }, 'Desde', desde), h('label', { class: 'campo' }, 'Hasta', hasta), h('label', { class: 'campo' }, 'Agrupar por', agrupar),
      h('button', { class: 'btn primario', type: 'button', onclick: generar }, 'Generar'),
      h('button', { class: 'btn', type: 'button', onclick: descargar }, 'Descargar CSV'),
      h('button', { class: 'btn', type: 'button', onclick: () => window.print() }, 'Imprimir')),
    aviso, zona);
  [desde, hasta, agrupar].forEach(x => x.addEventListener('change', generar));
  generar();
}
