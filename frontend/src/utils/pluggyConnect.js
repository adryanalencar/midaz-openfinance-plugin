// Loads the Pluggy Connect widget from Pluggy's CDN and opens it.
const PLUGGY_CONNECT_SRC = 'https://cdn.pluggy.ai/pluggy-connect/v2.7.0/pluggy-connect.js';

let loader = null;

function loadPluggyConnect() {
  if (window.PluggyConnect) return Promise.resolve(window.PluggyConnect);
  if (loader) return loader;

  loader = new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = PLUGGY_CONNECT_SRC;
    script.async = true;
    script.onload = () => {
      if (window.PluggyConnect) resolve(window.PluggyConnect);
      else reject(new Error('O widget do Pluggy carregou, mas não ficou disponível'));
    };
    script.onerror = () => {
      loader = null;
      script.remove();
      reject(new Error('Não foi possível carregar o widget do Pluggy'));
    };
    document.body.appendChild(script);
  });

  return loader;
}

/**
 * Opens the widget and resolves with the created item id.
 * Rejects on error; resolves with null if the user closes the widget without connecting.
 */
export async function openPluggyConnect({ connectToken, cnpj }) {
  const PluggyConnect = await loadPluggyConnect();

  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (fn, value) => {
      if (settled) return;
      settled = true;
      fn(value);
    };

    const widget = new PluggyConnect({
      connectToken,
      includeSandbox: import.meta.env.VITE_PLUGGY_INCLUDE_SANDBOX === 'true',
      ...(cnpj ? { openFinanceParameters: { cnpj } } : {}),
      onSuccess: ({ item }) => finish(resolve, item?.id || null),
      onError: (error) => finish(reject, new Error(error?.message || 'O Pluggy não conseguiu concluir a conexão')),
      onClose: () => finish(resolve, null)
    });

    widget.init();
  });
}
