package recieptservice.com.recieptservice;

// Servicio de impresión de Senraise (H10 y similares). Solo se declara lo que usamos: printEpson es la primera
// transacción del servicio real (código 1), así que el resto de métodos no hace falta declararlo.
// Tomado del SDK usado en coupons_android (PrinterInterface.java, DESCRIPTOR recieptservice.com.recieptservice.PrinterInterface).
interface PrinterInterface {
    void printEpson(in byte[] data);
}
