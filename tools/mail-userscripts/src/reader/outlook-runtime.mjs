// OWA moved from webpack to rspack. Both expose the same native chunk API;
// do not bind to a build's numbered modules or accept an unrelated runtime.
export function outlookChunkArray(page) {
  const arrays = [...new Set([page.rspackChunkOwa, page.webpackChunkOwa].filter(Array.isArray))];
  return arrays.length === 1 ? arrays[0] : null;
}

export function findOutlookFunction(require, text, exclude = '', factoryOnly = false) {
  const literals = Array.isArray(text) ? text : [text], found = [];
  const source = value => Function.prototype.toString.call(value);
  for (const [id, factory] of Object.entries(require.m || {})) {
    if (!literals.every(item => source(factory).includes(item))) continue;
    for (const value of Object.values(require(id) || {})) {
      if (typeof value !== 'function' || found.includes(value)) continue;
      const own = source(value);
      if ((factoryOnly || literals.every(item => own.includes(item))) && (!exclude || !own.includes(exclude))) found.push(value);
    }
  }
  if (found.length !== 1) throw Object.assign(new Error('email_page_contract_changed'), {code: 'email_page_contract_changed'});
  return found[0];
}
