/**
 * Converte um erro do axios em uma mensagem legível em português.
 * Nunca mascara a falha: a tela deve mostrar o erro real em vez de dados inventados.
 */
export function describeApiError(error, baseUrl) {
  if (!error) return 'Erro desconhecido.';

  const method = error.config?.method?.toUpperCase();
  const path = error.config?.url;
  const endpoint = method && path ? `${method} ${path}` : path;

  // Sem resposta: API fora do ar, CORS ou timeout
  if (!error.response) {
    if (error.code === 'ECONNABORTED') {
      return `A API do plugin não respondeu a tempo${endpoint ? ` (${endpoint})` : ''}.`;
    }
    return `Não foi possível conectar à API do plugin${baseUrl ? ` em ${baseUrl}` : ''}. Verifique se o serviço está rodando.`;
  }

  const { status, data } = error.response;
  const backendMessage = typeof data === 'string' ? data : data?.error || data?.message;

  // Rota inexistente: o Fiber responde 404 com o texto "Cannot GET /rota"
  const isUnknownRoute = !backendMessage || (typeof backendMessage === 'string' && backendMessage.startsWith('Cannot '));
  if (status === 404 && isUnknownRoute) {
    return `Este recurso ainda não existe na API do plugin${endpoint ? ` (${endpoint})` : ''}.`;
  }

  return `${backendMessage || 'A API do plugin retornou um erro.'} (HTTP ${status}${endpoint ? ` em ${endpoint}` : ''})`;
}
