import React, { useState } from 'react';
import { ReactKeycloakProvider } from '@react-keycloak/web';
import Keycloak, { KeycloakConfig, KeycloakInitOptions } from 'keycloak-js';
import ReportPage from './components/ReportPage';

const keycloakConfig: KeycloakConfig = {
  url: process.env.REACT_APP_KEYCLOAK_URL || 'http://localhost:8080',
  realm: process.env.REACT_APP_KEYCLOAK_REALM || 'reports-realm',
  clientId: process.env.REACT_APP_KEYCLOAK_CLIENT_ID || 'reports-frontend'
};
const keycloak = new Keycloak(keycloakConfig);
// The adapter generates state, nonce and verifier, sends the S256 challenge,
// and exchanges the code with the verifier. Tokens stay in adapter memory.
const initOptions: KeycloakInitOptions = {
  onLoad: 'check-sso',
  flow: 'standard',
  pkceMethod: 'S256',
  checkLoginIframe: false,
  redirectUri: window.location.origin + '/'
};

const App: React.FC = () => {
  const [authError, setAuthError] = useState(false);
  return (
    <ReactKeycloakProvider authClient={keycloak} initOptions={initOptions}
      onEvent={(event) => {
        if (['onAuthError', 'onAuthRefreshError', 'onInitError'].includes(event)) setAuthError(true);
        if (event === 'onAuthSuccess') setAuthError(false);
      }}
      LoadingComponent={<div className="p-8" role="status">{authError ? <><p>Ошибка подключения к службе входа.</p><button onClick={() => window.location.assign('/')}>Повторить</button></> : 'Подключение к службе входа…'}</div>}>
      <div className="App">
        {authError && <div role="alert" className="p-4 bg-red-100 text-red-700">
          Ошибка авторизации. Повторите вход.
          <button className="ml-4 underline" onClick={() => window.location.assign('/')}>Повторить</button>
        </div>}
        <ReportPage />
      </div>
    </ReactKeycloakProvider>
  );
};
export default App;
