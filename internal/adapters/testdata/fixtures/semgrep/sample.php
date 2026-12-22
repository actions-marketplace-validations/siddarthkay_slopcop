<?php

class Sample
{
    private static $instance;

    public function emptyCatch()
    {
        try {
            $this->work();
        } catch (IOException $e) { // want: code/empty-catch
        }
    }

    public function emptyCatchBeforeFinally()
    {
        try {
            $this->work();
        } catch (IOException $e) { // want: code/empty-catch
        } finally {
            $this->close();
        }
    }

    public function handledCatch()
    {
        try {
            $this->work();
        } catch (IOException $e) {
            $this->recover($e);
        }
    }

    public function debugPrint($value)
    {
        var_dump($value); // want: code/debug-logging
        print_r($value); // want: code/debug-logging
        $this->logger->debug(print_r($value, true));
        $this->logger->info('started');
    }

    public function redundantBoolean($ready)
    {
        if ($ready == true) { // want: structure/redundant-boolean
            return $this->work();
        }
        return $ready;
    }

    public function branchToBoolean($n)
    {
        if ($n > 3) { // want: structure/if-else-returns-boolean
            return true;
        } else {
            return false;
        }
    }

    public function branchToValue($n)
    {
        if ($n > 3) {
            return $this->work();
        } else {
            return false;
        }
    }

    public function broadCatch()
    {
        try {
            $this->work();
        } catch (Exception $e) { // want: code/broad-except
            $this->recover($e);
        }
    }

    public static function getInstance() // want: structure/singleton
    {
        return self::$instance;
    }

    public function sleepToSynchronise()
    {
        sleep(1); // want: code/sleep-to-fix-race
        usleep(500000); // want: code/sleep-to-fix-race
    }
}
