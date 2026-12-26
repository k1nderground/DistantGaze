export const messages={
 ru:{
  settings:'Настройки',language:'Язык',theme:'Тема',dark:'Тёмная',light:'Светлая',scale:'Размер текста',
  storage:'Хранение данных',portable:'В папке приложения',system:'В системе',
  connections:'Подключения',empty:'Нет сохранённых серверов',hint:'В этой версии доступны локальные настройки. Подключение по SSH пока недоступно.',
  notices:'Уведомления',none:'Уведомлений пока нет',saved:'Настройки сохранены',read:'Отметить прочитанным',
  close:'Закрыть',shutdown:'Остановить Core',logout:'Выйти',cancel:'Отмена',confirm:'Остановить локальное приложение во всех вкладках?',
  stopped:'Приложение остановлено',launch:'Для входа откройте запускатель DistantGaze.',auth:'Требуется вход',
  retry:'Обновить',load:'Загрузка…',failed:'Нет ответа от Core. Проверьте запуск приложения и обновите данные.',
  stale:'Настройки изменились в другой вкладке. Обновите данные перед сохранением.',
  offline:'Связь прервана. Переподключение…',split:'Ширина списка',expired:'Срок действия истёк',
  noJobs:'Заданий пока нет',jobs:'Задания',running:'Выполняется',queued:'В очереди',succeeded:'Готово',failedJob:'Ошибка',unknown:'Результат неизвестен',
  cancel_requested:'Отмена запрошена',canceled:'Отменено',back:'К подключениям',unread:'Непрочитанные',saving:'Сохранение…'
 },
 en:{
  settings:'Settings',language:'Language',theme:'Theme',dark:'Dark',light:'Light',scale:'Text size',
  storage:'Data storage',portable:'Application folder',system:'System',
  connections:'Connections',empty:'No saved servers',hint:'Local settings are available in this version. SSH connections are not available yet.',
  notices:'Notifications',none:'No notifications yet',saved:'Settings saved',read:'Mark as read',
  close:'Close',shutdown:'Stop Core',logout:'Sign out',cancel:'Cancel',confirm:'Stop the local application in all tabs?',
  stopped:'Application stopped',launch:'Open the DistantGaze launcher to sign in.',auth:'Sign in required',
  retry:'Refresh',load:'Loading…',failed:'Core did not respond. Check the launcher and refresh.',
  stale:'Another tab changed the settings. Refresh before saving.',
  offline:'Disconnected. Reconnecting…',split:'List width',expired:'Expired',
  noJobs:'No jobs yet',jobs:'Jobs',running:'Running',queued:'Queued',succeeded:'Completed',failedJob:'Failed',unknown:'Outcome unknown',
  cancel_requested:'Cancellation requested',canceled:'Canceled',back:'Back to connections',unread:'Unread',saving:'Saving…'
 }
}
export type Labels=typeof messages.en
