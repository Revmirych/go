Задание
Вопросы по заданию
Домашнее задание 12
Информация о задании
Дисциплина:
Разработка на Go

Тема:
Тема 12. Продвинутая инфраструктура. Kubernetes и мониторинг

Форма проверки:
Самопроверка. Студент выполняет задание и самостоятельно проверяет его.

Имя преподавателя:
Андрей Пешков

Время выполнения:
4 часа

Обратите внимание:
Данное домашнее задание — промежуточный этап подготовки итогового проекта. Оно не входит в систему оценки по дисциплине, его выполнение не принесёт вам баллов в итоговую оценку. Но не пренебрегайте его выполнением, этот этап нужен, чтобы вы могли полностью разобраться в предмете и выполнить индивидуальный проект на высокий балл.

Цели задания:
Научиться придавать проекту практичный продакшен-вид:

вся конфигурация — через переменные окружения,
управление — через Makefile,
стенд разворачивается одной командой локально и может быть запущен на удалённой виртуальной машине с Docker Compose.
Добавить корректное завершение сервиса и готовность /ready.

Правила приёма работы:
Прикрепить ссылку на выполненную работу в GitHub.

Дедлайн:
Срок сдачи — 7 дней после окончания вебинара.

 

Описание задания
В этом задании необходимо работать в двух сервисах и в инфраструктуре:

Ledger — выделяется в отдельный процесс с gRPC-сервером.
Gateway — становится gRPC-клиентом: все HTTP-эндпоинты вызывают Ledger по gRPC.
Docker Compose — разворачивает db + ledger + gateway.
Опционально: чек-лист по развёртыванию на виртуальной машине.
Создайте в корне репозитория каталог proto/ledger/v1/ и файл ledger.proto. В нём опишите:

Сообщения Transaction, Budget (поля, соответствующие доменным моделям), CreateTransactionRequest, CreateBudgetRequest, ListTransactionsResponse, ListBudgetsResponse.
Сообщение для отчёта, например ReportSummaryRequest { from string; to string; } и ReportSummaryResponse { map<string,double> totals = 1; }.
Сервис LedgerService с методами:
rpc AddTransaction(CreateTransactionRequest) returns (Transaction);
rpc ListTransactions(google.protobuf.Empty) returns (ListTransactionsResponse);
rpc SetBudget(CreateBudgetRequest) returns (Budget);
rpc ListBudgets(google.protobuf.Empty) returns (ListBudgetsResponse);
rpc GetReportSummary(ReportSummaryRequest) returns (ReportSummaryResponse).
Поле названий / типов подберите сами (строки, числа, даты), придерживаясь ваших текущих моделей.

Установите плагины:
go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
Сгенерируйте код в оба сервиса, чтобы Gateway и Ledger импортировали свой локальный сгенерированный пакет без лишних модулей:

1
2
3
4
5
# генерация в пакет ledger
protoc -I ./proto \
--go_out=./ledger --go_opt=paths=source_relative \
--go-grpc_out=./ledger --go-grpc_opt=paths=source_relative \
proto/ledger/v1/ledger.proto
1
2
3
4
5
# генерация в пакет gateway
protoc -I ./proto \
--go_out=./gateway --go_opt=paths=source_relative \
--go-grpc_out=./gateway --go-grpc_opt=paths=source_relative \
proto/ledger/v1/ledger.proto
Добавьте краткое описание этих команд в README.md или цель make proto.

В Ledger создайте gRPC-сервер:

Инициализируйте зависимости:

подключение к базе данных;
сервис бизнес-логики из домашнего задания 8.
Реализуйте серверный тип, удовлетворяющий сгенерированному интерфейсу LedgerServiceServer, и проксируйте вызовы к вашему слою сервиса:

AddTransaction → валидация / правило бюджета → вставка в базу данных → вернуть Transaction;
ListTransactions → чтение из базы данных → вернуть список.
SetBudget / ListBudgets → работа с бюджетами;
GetReportSummary → конкурентный расчёт из домашнего задания 9 → вернуть суммы по категориям.
Сопоставляйте доменные ошибки в gRPC-статусы:

невалидные данные → codes.InvalidArgument;
«превышен бюджет» → codes.FailedPrecondition или codes.Aborted;
внутренние ошибки → codes.Internal.
Запустите сервер на 0.0.0.0:50051, порт возьмите из env, по умолчанию 50051.

Обновите Gateway так, чтобы все HTTP-эндпоинты вызывали Ledger по gRPC:

На старте приложения создайте gRPC-клиент, адрес возьмите из env LEDGER_ADDR, например, ledger:50051 в Compose; локально — localhost:50051.

В обработчиках HTTP (POST/GET /api/transactions, POST/GET /api/budgets, /api/reports/summary, POST /api/transactions/bulk):

формируйте gRPC-запросы из ваших DTO;
передавайте контекст с таймаутом из middleware (домашнее здание 9);
интерпретируйте коды gRPC-ошибок в HTTP-статусы:
InvalidArgument → 400;
FailedPrecondition/Aborted («budget exceeded») → 409;
DeadlineExceeded → 504;
прочие → 500.
Уберите прямые вызовы доменного сервиса из Gateway: теперь вход в бизнес-логику только через gRPC-клиент.

Расширьте docker-compose.yml до db + ledger + gateway:

db — без изменений: PostgreSQL + healthcheck.
ledger — build: ./ledger, переменные окружения для базы данных (DATABASE_URL и пр.), порт 50051 не обязательно публиковать наружу (общение — внутри сети Compose). Сделайте depends_on от db, можно без healthcheck на первом шаге.
gateway — build: ./gateway, depends_on: [db, ledger], проброс 8080:8080, переменная LEDGER_ADDR=ledger:50051.
Примечание: миграции Goose по-прежнему применяются до старта приложений или вашим entrypoint-скриптом, если он есть.

Разверните стенд и убедитесь, что HTTP-эндпоинты работают, а фактическая логика идёт через gRPC:

docker compose up -d db → примените миграции Goose к базе данных, как в домашнем задании 7.
docker compose up -d ledger — посмотрите лог: сервер слушает :50051.
docker compose up -d gateway — лог: подключился к LEDGER_ADDR.
Проверьте HTTP — те же команды curl, что и раньше:
POST /api/budgets, GET /api/budgets;
POST /api/transactions, GET /api/transactions;
GET /api/reports/summary?from=…&to=…;
POST /api/transactions/bulk.
Убедитесь, что при ошибках маппинг кодов соответствует правилам в пункте 4 данного домашнего задания.

В итоге в проекте:

Не меняется: домен, сервис, репозитории, HTTP-контракты наружу.
Добавляется: .proto, gRPC-сервер / клиент, переменная LEDGER_ADDR, третий сервис в compose.
Создайте Makefile в корне проекта с целями:

make build — сборка бинаря Gateway и Ledger;
make test — запуск тестов go test ./…;
make migrate-up / make migrate-down — применение / откат миграций Goose (использует DATABASE_URL из .env);
make compose-up / make compose-down — развернуть / остановить стенд через Docker Compose;
make logs — поток логов gateway и db (удобно для проверки);
make proto — команды protoc из пункта 2 данного домашнего задания.
В README зафиксируйте переменные окружения (LEDGER_ADDR, DATABASE_URL, порты и таймауты). Убедитесь, что docker-compose.yml читает переменные окружения (порт, DSN и т.д.).

Обновите README, чтобы локальный запуск выглядел как:

1
2
3
4
cp .env.example .env     # заполнить значения
make migrate-up          # применить миграции к локальной БД/compose
make compose-up          # поднять db + gateway + ledger
# проверки:curl http://localhost:8080/pingcurl http://localhost:8080/api/transactions
Все цели должны работать, опираясь на .env / переменные окружения. Закоммитьте изменения и обновите репозиторий.

(выполнение по желанию) Создайте gateway/README_DEPLOY.md с пошаговыми командами для публикации стенда на любой виртуальной машине. Минимальные требования: Linux (Ubuntu 22.04+ или другой актуальный дистрибутив), 2 vCPU, 2 ГБ RAM, 1 публичный IP. Пример содержания чек-листа:
Подключение по SSH:
ssh root@<VM_IP>

Обновление пакетов и установка Docker + Compose-плагина (для Ubuntu):

1
2
3
sudo apt update && sudo apt -y upgrade
sudo apt -y install docker.io docker-compose-plugin
sudo usermod -aG docker $USER  # опционально, чтобы запускать без sudo
Клонирование репозитория и подготовка окружения:
1
2
git clone <URL_вашего_репозитория>.git cashapp && cd cashapp
cp .env.example .env   # заполните переменные (DATABASE_URL, LEDGER_ADDR=ledger:50051 и т.д.)
Открытие нужного порта в фаерволе, если UFW включён:
sudo ufw allow 8080/tcp

Применение миграций к базе данных (если база данных в compose, убедитесь, что порт проброшен, либо запускайте Goose внутри сети):

1
2
3
docker compose up -d db
# дождитесь готовности БД, затем:
make migrate-up
Запуск сервисов:
1
2
docker compose up -d ledger gateway
docker compose ps
Проверка извне:
1
2
curl http://<VM_IP>:8080/ping
curl http://<VM_IP>:8080/api/transactions
В самом файле перечислите только те команды, которые вы реально используете. Это будет ваш персональный чек-лист деплоя.

 

Чек-лист самопроверки
Создан proto/ledger/v1/ledger.proto с сообщениями и сервисом LedgerService (методы для транзакций, бюджетов, отчёта).
Установлены protoc-gen-go и protoc-gen-go-grpc.
Код сгенерирован и в ledger, и в gateway; добавлена цель make proto / описание в README.
gRPC-сервер стартует (порт из env, по умолчанию :50051), методы вызывают слой сервиса.
Доменные ошибки маппятся в коды gRPC (InvalidArgument, FailedPrecondition/Aborted, Internal).
На старте создаётся gRPC-клиент по LEDGER_ADDR.
Все HTTP-эндпоинты вызывают gRPC-методы Ledger, используют контекст с таймаутом.
Коды gRPC корректно переведены в HTTP-статусы (400, 409, 504, 500).
В compose добавлен сервис ledger (build из ./ledger, env для базы данных).
gateway зависит от db и ledger, получает LEDGER_ADDR=ledger:50051, публикует 8080:8080.
Миграции применяются до старта приложений или entrypoint-скриптом.
После docker compose up HTTP-эндпоинты работают; данные пишутся в базу данных; отчёты и bulk работают.
При ошибках видны ожидаемые коды (400, 409, 504, 500).
Код успешно компилируется и выполняется; результаты соответствуют заданным условиям. Изменения закоммичены и загружены в репозиторий.
В README описаны генерация protoc, переменные среды, команды запуска/проверки.
В Makefile есть цель proto и команды compose-up/down, migrate-up.
Выполнение по желанию:

Добавлен README_DEPLOY.md с реальными командами для запуска на виртуальной машине (SSH, установка Docker Compose, .env, миграции, запуск, открытие порта, проверка по http://<IP>:8080/…)
Задание для самостоятельной работы
Выполните его и загрузите решение. Это задание не проверяют эксперты, но оно поможет вам закрепить знания.
