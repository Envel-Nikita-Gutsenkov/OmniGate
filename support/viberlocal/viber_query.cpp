#include <QCoreApplication>
#include <QSqlDatabase>
#include <QSqlQuery>
#include <QSqlError>
#include <QSqlRecord>
#include <QVariant>
#include <QJsonDocument>
#include <QJsonArray>
#include <QJsonObject>
#include <iostream>
#include <cstdlib>
#include <string>

int main(int argc, char *argv[]) {
    QCoreApplication app(argc, argv);
    if (argc < 2) { std::cerr << "Usage: viber_query \"SQL\" [limit]\n"; return 1; }
    const char *key_env = std::getenv("VIBER_HEXKEY");
    const char *db_env  = std::getenv("VIBER_DB_PATH");
    if (!key_env || !db_env) { std::cerr << "need VIBER_HEXKEY and VIBER_DB_PATH\n"; return 1; }
    // The key is interpolated into a PRAGMA literal; accept only 64 hex chars.
    std::string key(key_env);
    if (key.size() != 64 || key.find_first_not_of("0123456789abcdefABCDEF") != std::string::npos) {
        std::cerr << "VIBER_HEXKEY must be 64 hex characters\n"; return 1;
    }
    QString sql = QString::fromUtf8(argv[1]);
    int limit = (argc >= 3) ? atoi(argv[2]) : 500;
    QSqlDatabase db = QSqlDatabase::addDatabase("QSQLITE");
    db.setDatabaseName(db_env);
    if (!db.open()) {
        QJsonObject err; err["error"] = db.lastError().text();
        std::cout << QJsonDocument(err).toJson(QJsonDocument::Compact).toStdString() << std::endl; return 1;
    }
    QSqlQuery q(db);
    q.exec(QString("PRAGMA hexkey='%1'").arg(key_env));
    if (!q.exec(sql)) {
        QJsonObject err; err["error"] = q.lastError().text();
        std::cout << QJsonDocument(err).toJson(QJsonDocument::Compact).toStdString() << std::endl;
        db.close(); return 1;
    }
    int ncols = q.record().count();
    QJsonArray columns;
    for (int i = 0; i < ncols; i++) columns.append(q.record().fieldName(i));
    QJsonArray rows; int count = 0;
    while (q.next() && count < limit) {
        QJsonObject row;
        for (int i = 0; i < ncols; i++) {
            QVariant val = q.value(i);
            row[q.record().fieldName(i)] = val.isNull() ? QJsonValue::Null : QJsonValue(val.toString());
        }
        rows.append(row); count++;
    }
    QJsonObject result; result["columns"] = columns; result["rows"] = rows; result["count"] = count;
    std::cout << QJsonDocument(result).toJson(QJsonDocument::Compact).toStdString() << std::endl;
    db.close();
    return 0;
}
