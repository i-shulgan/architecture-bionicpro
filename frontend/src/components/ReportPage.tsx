import React, { useEffect, useState } from 'react';
import { useKeycloak } from '@react-keycloak/web';

type Report = {
  status: 'ready' | 'no_data' | 'pending';
  period: string;
  generated_at?: string;
  report: {device_ids: string[]; samples: number; movements: number;
    average_latency_ms: number; min_battery_percent: number} | null;
};
const messages: Record<string, string> = {
  authentication_required: 'Войдите в систему.', invalid_token: 'Сессия истекла. Повторите вход.',
  report_access_denied: 'Для отчётов нужна роль пользователя протеза.',
  user_override_forbidden: 'Можно получить только собственный отчёт.',
  invalid_period: 'Укажите корректную дату.', reports_unavailable: 'Сервис отчётов временно недоступен.',
  identity_service_unavailable: 'Служба входа временно недоступна.'
};
const yesterday = () => new Date(Date.now() - 86400000).toISOString().slice(0, 10);

const ReportPage: React.FC = () => {
  const { keycloak, initialized } = useKeycloak();
  const [period, setPeriod] = useState(yesterday);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<Report | null>(null);
  useEffect(() => { if (!keycloak.authenticated) setResult(null); }, [keycloak.authenticated]);

  const getReport = async () => {
    setLoading(true); setError(null); setResult(null);
    try {
      await keycloak.updateToken(30);
      if (!keycloak.authenticated || !keycloak.token) throw new Error('Войдите в систему.');
      const response = await fetch(`${process.env.REACT_APP_API_URL || '/api'}/reports?period=${encodeURIComponent(period)}`, {
        headers: { Authorization: `Bearer ${keycloak.token}` }, cache: 'no-store',
        signal: AbortSignal.timeout(15000)
      });
      if (!response.headers.get('content-type')?.includes('application/json')) {
        throw new Error('Сервис отчётов временно недоступен. Попробуйте позже.');
      }
      const body = await response.json();
      if (!response.ok && !(response.status === 409 && body.status === 'pending')) {
        throw new Error(messages[body.detail?.code] || 'Не удалось получить отчёт. Попробуйте позже.');
      }
      setResult(body);
    } catch (err) {
      setError(err instanceof Error && !['TypeError', 'SyntaxError', 'AbortError', 'TimeoutError'].includes(err.name)
        ? err.message : 'Не удалось получить отчёт. Проверьте соединение или повторите вход.');
    } finally { setLoading(false); }
  };
  const download = () => {
    const url = URL.createObjectURL(new Blob([JSON.stringify(result, null, 2)], { type: 'application/json' }));
    const link = document.createElement('a');
    link.href = url; link.download = `bionicpro-report-${result?.period}.json`; link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  const login = () => { keycloak.login().catch(() => setError('Не удалось начать вход. Повторите попытку.')); };
  if (!initialized) return <div role="status">Загрузка…</div>;
  return (
    <div className="flex flex-col items-center justify-center min-h-screen bg-gray-100">
      <div className="p-8 bg-white rounded-lg shadow-md max-w-xl w-full">
        <h1 className="text-2xl font-bold mb-6">Отчёты BionicPRO</h1>
        {!keycloak.authenticated ? <button onClick={login} className="px-4 py-2 bg-blue-500 text-white rounded hover:bg-blue-600">Войти</button> : <>
          <p className="mb-4 text-gray-600">Данные за сутки UTC. Обновляются ежедневно.</p>
          <label htmlFor="period" className="block mb-2">Дата отчёта</label>
          <input id="period" type="date" value={period} disabled={loading}
            onChange={(event) => { setPeriod(event.target.value); setResult(null); }}
            onInput={(event) => { setPeriod(event.currentTarget.value); setResult(null); }}
            className="border rounded p-2 mb-4 w-full" />
          <button onClick={getReport} disabled={loading || !period}
            className="px-4 py-2 bg-blue-500 text-white rounded hover:bg-blue-600 disabled:opacity-50">
            {loading ? 'Загрузка…' : 'Получить отчёт'}
          </button>
          <button onClick={() => { setResult(null); keycloak.logout({ redirectUri: window.location.origin + '/' }).catch(() => setError('Не удалось выйти.')); }}
            className="ml-4 underline">Выйти</button>
          <div aria-live="polite" className="mt-4">
            {result?.status === 'pending' && <p>Этот период ещё не обработан. Попробуйте позже.</p>}
            {result?.status === 'no_data' && <p>Период обработан, данных о ваших протезах нет.</p>}
            {result?.status === 'ready' && result.report && <>
              <h2 className="font-bold">Отчёт за {result.period}</h2>
              <dl className="my-4 space-y-2">
                <dt>Протезы</dt><dd>{result.report.device_ids.join(', ')}</dd>
                <dt>Записей телеметрии / движений</dt><dd>{result.report.samples} / {result.report.movements}</dd>
                <dt>Среднее время отклика</dt><dd>{result.report.average_latency_ms} мс</dd>
                <dt>Минимальный заряд</dt><dd>{result.report.min_battery_percent}%</dd>
              </dl>
              <button onClick={download} className="underline text-blue-600">Скачать JSON</button>
            </>}
          </div>
        </>}
        {error && <div role="alert" className="mt-4 p-4 bg-red-100 text-red-700 rounded">{error}</div>}
      </div>
    </div>
  );
};
export default ReportPage;
