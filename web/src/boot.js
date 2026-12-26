// Загружает интерфейс и повторяет попытку, если загрузка сорвалась. Windows
// изредка обрывает её с ошибкой ERR_NO_BUFFER_SPACE, и без повтора окно
// осталось бы пустым.
'use strict';
(function load(left) {
  const s = document.createElement('script');
  s.type = 'module';
  s.src = '/app.js';
  s.onerror = () => {
    s.remove();
    if (left) setTimeout(load, 400, left - 1);
    else document.body.textContent = 'Окно не загрузилось. Закройте его и откройте «Кузню» ещё раз.';
  };
  document.head.append(s);
})(10);
